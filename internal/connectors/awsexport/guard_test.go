package awsexport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	"github.com/aws/smithy-go/middleware"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
)

func openStore(t *testing.T, c *Connector, conn connectors.Connection) *store {
	t.Helper()
	cfg, err := ParseConfig(conn.Config)
	if err != nil {
		t.Fatal(err)
	}
	st, err := c.open(context.Background(), conn, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestMiddlewareBlocksWritesAndOtherScopes(t *testing.T) {
	c, s, logs := setup(t)
	st := openStore(t, c, connection(t, "ccd-focus", nil))
	ctx := context.Background()
	key := aws.String("billing/ccd-focus/x.csv.gz")
	calls := map[string]func() error{
		"PutObject": func() error {
			_, err := st.api.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(fakes.S3Bucket), Key: key, Body: strings.NewReader("x")})
			return err
		},
		"DeleteObject": func() error {
			_, err := st.api.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(fakes.S3Bucket), Key: key})
			return err
		},
		"CopyObject": func() error {
			_, err := st.api.CopyObject(ctx, &s3.CopyObjectInput{Bucket: aws.String(fakes.S3Bucket), Key: key, CopySource: aws.String("my-billing/a")})
			return err
		},
		"another bucket": func() error {
			_, err := st.api.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String("other"), Prefix: aws.String("billing/ccd-focus/")})
			return err
		},
		"a list outside the export path": func() error {
			_, err := st.api.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(fakes.S3Bucket), Prefix: aws.String("billing/")})
			return err
		},
		"a key outside the export path": func() error {
			_, err := st.api.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(fakes.S3Bucket), Key: aws.String("billing/other/ccd-outside-00001.csv.gz"), IfMatch: aws.String(`"x"`)})
			return err
		},
		"a GetObject without If-Match": func() error {
			_, err := st.api.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(fakes.S3Bucket), Key: key})
			return err
		},
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, connectors.ErrBlocked) {
			t.Errorf("%s: want blocked, got %v", name, err)
		}
	}
	if n := len(s.Requests()); n != 0 {
		t.Fatalf("the fake recorded %d requests", n)
	}
	if n := strings.Count(logs.String(), "operation blocked"); n != len(calls) {
		t.Fatalf("want %d log entries, got %d: %s", len(calls), n, logs.String())
	}
}

// TestMiddlewareBlocksEachOtherS3Operation calls each operation of the S3 client other than the two of the
// connector. Each call fails, and the fake records no request.
func TestMiddlewareBlocksEachOtherS3Operation(t *testing.T) {
	c, s, _ := setup(t)
	st := openStore(t, c, connection(t, "ccd-focus", nil))
	client := reflect.ValueOf(st.api)
	ctxType := reflect.TypeFor[context.Context]()
	calls, blocked := 0, 0
	for i := range client.NumMethod() {
		m := client.Type().Method(i)
		if m.Name == opList || m.Name == opGet {
			continue
		}
		mt := client.Method(i).Type()
		if mt.NumIn() != 3 || mt.In(0) != ctxType || mt.In(1).Kind() != reflect.Pointer || !strings.HasSuffix(mt.In(1).Elem().Name(), "Input") {
			continue
		}
		in := reflect.New(mt.In(1).Elem())
		fill(in.Elem())
		out := client.Method(i).Call([]reflect.Value{reflect.ValueOf(context.Background()), in})
		err, _ := out[1].Interface().(error)
		if err == nil {
			t.Errorf("%s: the call did not fail", m.Name)
		}
		calls++
		// An input without its required values fails the validation of the SDK, which runs before the guard.
		var invalid smithy.InvalidParamsError
		switch {
		case errors.Is(err, connectors.ErrBlocked):
			blocked++
		case !errors.As(err, &invalid):
			t.Errorf("%s: want blocked, got %v", m.Name, err)
		}
	}
	if calls < 90 || blocked < calls/2 {
		t.Fatalf("the guard blocked %d of %d operations", blocked, calls)
	}
	if n := len(s.Requests()); n != 0 {
		t.Fatalf("the fake recorded %d requests", n)
	}
}

// fill gives each string pointer of an input a value in the export, so that the validation of the SDK passes.
func fill(v reflect.Value) {
	for i := range v.NumField() {
		f := v.Field(i)
		if !f.CanSet() || f.Kind() != reflect.Pointer || f.Type().Elem().Kind() != reflect.String {
			continue
		}
		value := "x"
		switch v.Type().Field(i).Name {
		case "Bucket":
			value = fakes.S3Bucket
		case "Key", "Prefix":
			value = "billing/ccd-focus/x"
		}
		f.Set(reflect.ValueOf(&value))
	}
}

func TestTransportGuard(t *testing.T) {
	s := &store{bucket: "my-billing", path: "billing/ccd-focus/", host: "my-billing.s3.us-east-1.amazonaws.com"}
	virtual := &transportGuard{store: s}
	dotted := &transportGuard{store: &store{bucket: "my.billing", path: s.path, host: "s3.us-east-1.amazonaws.com"}, pathStyle: true}
	dotdot := &transportGuard{store: &store{bucket: "my.billing", path: "../evil/ccd-focus/", host: "s3.us-east-1.amazonaws.com"}, pathStyle: true}
	list := "?list-type=2&prefix=billing%2Fccd-focus%2F&delimiter=%2F"
	cases := []struct {
		guard  *transportGuard
		method string
		url    string
		ok     bool
	}{
		{virtual, http.MethodGet, "https://my-billing.s3.us-east-1.amazonaws.com/" + list, true},
		{virtual, http.MethodGet, "https://my-billing.s3.us-east-1.amazonaws.com/billing/ccd-focus/a.csv.gz?x-id=GetObject", true},
		{dotted, http.MethodGet, "https://s3.us-east-1.amazonaws.com/my.billing" + list, true},
		{dotted, http.MethodGet, "https://s3.us-east-1.amazonaws.com/my.billing/billing/ccd-focus/a.csv.gz?x-id=GetObject", true},
		{virtual, http.MethodPut, "https://my-billing.s3.us-east-1.amazonaws.com/billing/ccd-focus/a.csv.gz?x-id=PutObject", false},
		{virtual, http.MethodDelete, "https://my-billing.s3.us-east-1.amazonaws.com/billing/ccd-focus/a.csv.gz", false},
		{virtual, http.MethodPost, "https://my-billing.s3.us-east-1.amazonaws.com/?delete", false},
		{virtual, http.MethodGet, "https://other.s3.us-east-1.amazonaws.com/" + list, false},
		{virtual, http.MethodGet, "https://my-billing.s3.dualstack.us-east-1.amazonaws.com/" + list, false},
		{virtual, http.MethodGet, "https://my-billing.s3.us-east-1.amazonaws.com/?list-type=2&prefix=billing%2F", false},
		{virtual, http.MethodGet, "https://my-billing.s3.us-east-1.amazonaws.com/?versions&prefix=billing%2Fccd-focus%2F", false},
		{virtual, http.MethodGet, "https://my-billing.s3.us-east-1.amazonaws.com/billing/ccd-focus/a.csv.gz?acl", false},
		{virtual, http.MethodGet, "https://my-billing.s3.us-east-1.amazonaws.com/billing/ccd-focus/a.csv.gz?x-id=GetObjectAcl", false},
		{virtual, http.MethodGet, "https://my-billing.s3.us-east-1.amazonaws.com/billing/other/a.csv.gz", false},
		{virtual, http.MethodGet, "https://my-billing.s3.us-east-1.amazonaws.com/billing/ccd-focus/../other/a.csv.gz", false},
		{virtual, http.MethodGet, "https://my-billing.s3.us-east-1.amazonaws.com/billing%2Fccd-focus%2Fa.csv.gz", false},
		{dotted, http.MethodGet, "https://s3.us-east-1.amazonaws.com/other/billing/ccd-focus/a.csv.gz", false},
		{dotted, http.MethodGet, "https://s3.us-east-1.amazonaws.com/my.billingx/billing/ccd-focus/a.csv.gz", false},
		{virtual, http.MethodGet, "https://my-billing.s3.us-east-1.amazonaws.com/billing/ccd-focus/%2E%2E/a.csv.gz", false},
		{virtual, http.MethodGet, "https://my-billing.s3.us-east-1.amazonaws.com/billing/ccd-focus/./a.csv.gz", false},
		{virtual, http.MethodGet, "https://my-billing.s3.us-east-1.amazonaws.com//billing/ccd-focus/a.csv.gz", false},
		{dotted, http.MethodGet, "https://s3.us-east-1.amazonaws.com/my.billing/billing/ccd-focus/../../evil/a.csv.gz", false},
		{dotted, http.MethodGet, "https://s3.us-east-1.amazonaws.com/my.billing/" + list, false},
		// A prefix with .. that a save from an older version kept: the request would leave the bucket.
		{dotdot, http.MethodGet, "https://s3.us-east-1.amazonaws.com/my.billing/../evil/ccd-focus/a.csv.gz", false},
		{dotdot, http.MethodGet, "https://s3.us-east-1.amazonaws.com/my.billing/%2E%2E/evil/ccd-focus/a.csv.gz", false},
	}
	for _, tc := range cases {
		u, err := url.Parse(tc.url)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := tc.guard.permits(&http.Request{Method: tc.method, URL: u}); ok != tc.ok {
			t.Errorf("%s %s: want %v", tc.method, tc.url, tc.ok)
		}
	}
}

// captured stops a request before it leaves the computer and keeps its URL.
type captured struct{ url *url.URL }

var errCaptured = errors.New("captured")

func (c *captured) option(o *s3.Options) {
	o.APIOptions = append(o.APIOptions, func(s *middleware.Stack) error {
		return s.Deserialize.Add(middleware.DeserializeMiddlewareFunc("Capture", func(ctx context.Context, in middleware.DeserializeInput, next middleware.DeserializeHandler) (middleware.DeserializeOutput, middleware.Metadata, error) {
			c.url = in.Request.(*smithyhttp.Request).URL
			return middleware.DeserializeOutput{}, middleware.Metadata{}, errCaptured
		}), middleware.After)
	})
}

// TestOnlyTheFieldsDecideTheAddress shows that the shared config and the AWS variables do not change the address of
// the requests: no endpoint_url, no AWS_ENDPOINT_URL, no dual-stack, and no FIPS endpoint.
func TestOnlyTheFieldsDecideTheAddress(t *testing.T) {
	config := "[profile prod]\nregion = eu-west-1\nendpoint_url = http://127.0.0.1:1\nuse_dualstack_endpoint = true\nuse_fips_endpoint = true\n"
	fakes.AWSHome(t, config, "[prod]\naws_access_key_id = AKIDPROD\naws_secret_access_key = x\n")
	t.Setenv("AWS_ENDPOINT_URL", "http://127.0.0.1:2")
	t.Setenv("AWS_ENDPOINT_URL_S3", "http://127.0.0.1:3")
	t.Setenv("AWS_USE_DUALSTACK_ENDPOINT", "true")
	t.Setenv("AWS_USE_FIPS_ENDPOINT", "true")
	t.Setenv("AWS_REGION", "ap-south-1")
	cases := []struct{ bucket, host, path string }{
		{"my-billing", "my-billing.s3.us-east-1.amazonaws.com", "/billing/ccd-focus/x"},
		{"my.billing", "s3.us-east-1.amazonaws.com", "/my.billing/billing/ccd-focus/x"},
	}
	for _, tc := range cases {
		c := New(slogDiscard())
		c.endpoint = ""
		conn := connection(t, "ccd-focus", map[string]any{"bucket": tc.bucket, "auth": "profile", "profile": "prod"})
		st := openStore(t, c, conn)
		var cap captured
		_, err := st.api.GetObject(context.Background(), &s3.GetObjectInput{Bucket: aws.String(tc.bucket), Key: aws.String("billing/ccd-focus/x"), IfMatch: aws.String(`"e"`)}, cap.option)
		if !errors.Is(err, errCaptured) {
			t.Fatalf("%s: %v", tc.bucket, err)
		}
		if cap.url.Scheme != "https" || cap.url.Host != tc.host || cap.url.Path != tc.path || st.host != tc.host {
			t.Fatalf("%s: the request goes to %s, the guard permits %s", tc.bucket, cap.url, st.host)
		}
	}
}

func TestPolicyMatchesTheOperations(t *testing.T) {
	b, err := os.ReadFile("../../../docs/permissions/aws-export.json")
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != policyTemplate {
		t.Fatalf("docs/permissions/aws-export.json and the policy of the setup helper differ")
	}
	var policy struct {
		Statement []struct{ Action string }
	}
	if err := json.Unmarshal(b, &policy); err != nil {
		t.Fatal(err)
	}
	actions := map[string]string{opList: "s3:ListBucket", opGet: "s3:GetObject"}
	var want, got []string
	for _, op := range New(slogDiscard()).AllowedOperations() {
		want = append(want, actions[op.Path])
	}
	for _, s := range policy.Statement {
		got = append(got, s.Action)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("policy actions %v, want %v", got, want)
	}
}

func TestPolicyFile(t *testing.T) {
	got := Policy("my-billing", "billing/ccd-focus/")
	if !strings.Contains(got, `"Resource": "arn:aws:s3:::my-billing/billing/ccd-focus/*"`) || !strings.Contains(got, `"s3:prefix": "billing/ccd-focus/*"`) {
		t.Fatal(got)
	}
	if !json.Valid([]byte(got)) || !bytes.HasSuffix([]byte(got), []byte("}\n")) {
		t.Fatal("the policy is not valid JSON")
	}
	// An S3 prefix can have any character. The policy keeps each one as a plain character.
	got = Policy("my-billing", `a"b\c*d?e$f/x*/`)
	var policy struct {
		Statement []struct {
			Resource  string
			Condition map[string]map[string]string
		}
	}
	if err := json.Unmarshal([]byte(got), &policy); err != nil {
		t.Fatalf("the policy is not valid JSON: %v", err)
	}
	if r := policy.Statement[1].Resource; r != `arn:aws:s3:::my-billing/a"b\c${*}d${?}e${$}f/x${*}/*` {
		t.Fatalf("resource %s", r)
	}
	if p := policy.Statement[0].Condition["StringLike"]["s3:prefix"]; p != `a"b\c${*}d${?}e${$}f/x${*}/*` {
		t.Fatalf("prefix %s", p)
	}
}

func slogDiscard() *slog.Logger { return slog.New(slog.DiscardHandler) }
