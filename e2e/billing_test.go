//go:build e2e

package e2e

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
)

// The golden export of the fake S3 has the months July to October 2026. The test moves September 2026 to the month
// before the current month, which is always a watched month, and drops the other months. October holds the end of
// the September period.
const (
	focusPath  = "billing/ccd-focus/"
	goldenSep  = "2026-09"
	goldenNext = "2026-10"
)

// fakeCloudBin is a build with the tag fakecloud. Only this build sends the requests of the billing connections to
// CCD_FAKE_CLOUD_URL (section 10.4, item 11).
func fakeCloudBin(t *testing.T) string {
	t.Helper()
	bin := os.Getenv("CCD_FAKECLOUD_BIN")
	if bin == "" {
		bin = filepath.Join("..", "bin", "ccd-fakecloud")
	}
	abs, err := filepath.Abs(bin)
	if err == nil {
		_, err = os.Stat(abs)
	}
	if err != nil {
		t.Skipf("cannot find %s: %v. Run \"go build -tags fakecloud -o bin/ccd-fakecloud ./cmd/ccd\" first, or set CCD_FAKECLOUD_BIN.", bin, err)
	}
	return abs
}

// cloudEnv is the environment of ccd: no cloud credentials and no AWS files of the user (section 10.4, item 14).
func cloudEnv(t *testing.T, cloudURL string) []string {
	t.Helper()
	home := t.TempDir()
	awsFile := filepath.Join(home, "aws-config")
	if err := os.WriteFile(awsFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, e := range os.Environ() {
		name, _, _ := strings.Cut(e, "=")
		if strings.HasPrefix(name, "AWS_") || strings.HasPrefix(name, "AZURE_") || strings.HasPrefix(name, "CLOUDSDK_") ||
			name == "GOOGLE_APPLICATION_CREDENTIALS" || name == "HOME" || name == "CCD_SECRET_STORE" {
			continue
		}
		env = append(env, e)
	}
	return append(env, "HOME="+home, "CCD_SECRET_STORE=file", "CCD_FAKE_CLOUD_URL="+cloudURL,
		"AWS_CONFIG_FILE="+awsFile, "AWS_SHARED_CREDENTIALS_FILE="+awsFile)
}

// moveSeptember replaces the golden months of the export with September 2026 as the month before now.
func moveSeptember(t *testing.T, s3 *fakes.S3, now time.Time) (month string) {
	t.Helper()
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	prev, next := first.AddDate(0, -1, 0).Format("2006-01"), first.Format("2006-01")
	move := strings.NewReplacer(goldenSep, prev, goldenNext, next)
	golden := map[string][]byte{}
	for _, key := range s3.Keys(focusPath) {
		golden[key] = s3.Object(key)
		s3.RemoveObject(key)
	}
	for key, body := range golden {
		if !strings.Contains(key, "BILLING_PERIOD="+goldenSep+"/") {
			continue
		}
		if strings.HasSuffix(key, ".csv.gz") {
			body = gzipText(t, move.Replace(gunzipText(t, body)))
		} else {
			body = []byte(move.Replace(string(body)))
		}
		modified := fakes.S3Modified
		if strings.HasSuffix(key, "Manifest.json") {
			modified = modified.Add(5 * time.Minute)
		}
		s3.SetObject(move.Replace(key), body, modified)
	}
	return prev
}

func gunzipText(t *testing.T, b []byte) string {
	t.Helper()
	r, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	text, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func gzipText(t *testing.T, text string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestBillingConnectionWithTheCLI(t *testing.T) {
	bin := fakeCloudBin(t)
	s3 := fakes.NewS3(t)
	month := moveSeptember(t, s3, time.Now().UTC())
	env := cloudEnv(t, s3.Server.URL)
	ws := t.TempDir()
	run := func(stdin string, args ...string) (string, int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, append(args, "--workspace", ws)...)
		cmd.Env, cmd.Stdin = env, strings.NewReader(stdin)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		var exit *exec.ExitError
		switch {
		case err == nil:
			return out.String(), 0
		case errors.As(err, &exit):
			return out.String(), exit.ExitCode()
		}
		t.Fatalf("run ccd %v: %v", args, err)
		return "", 0
	}
	ok := func(args ...string) string {
		t.Helper()
		out, code := run("", args...)
		if code != 0 {
			t.Fatalf("ccd %v: exit code %d\n%s", args, code, out)
		}
		return out
	}

	// The test after the add fails, because the bucket is empty.
	if out, code := run("", "connections", "add", "aws_export", "--name", "AWS billing"); code != 5 || !strings.Contains(out, "Add the bucket of the export.") {
		t.Fatalf("add: exit code %d\n%s", code, out)
	}
	for _, field := range [][2]string{{"bucket", fakes.S3Bucket}, {"prefix", "billing"}, {"export", "ccd-focus"}, {"auth", "access_key"}, {"access_key_id", "AKIDEXAMPLE"}} {
		ok("connections", "set", "AWS billing", field[0], field[1])
	}
	if out, code := run("SECRETMARKERwJalrXUtnFEMI\n", "connections", "set-secret", "AWS billing"); code != 0 || strings.Contains(out, "SECRETMARKER") {
		t.Fatalf("set-secret: exit code %d\n%s", code, out)
	}
	if out := ok("connections", "test", "AWS billing"); !strings.Contains(out, "Connected to the bucket my-billing in us-east-1.") ||
		!strings.Contains(out, "Found a FOCUS export with 1 month") {
		t.Fatalf("test:\n%s", out)
	}

	out := ok("fetch", "AWS billing")
	if !strings.Contains(out, "AWS billing") || strings.Contains(out, "SECRETMARKER") {
		t.Fatalf("fetch:\n%s", out)
	}
	if out := ok("imports", "list"); !strings.Contains(out, "AWS billing, "+monthName(t, month)) {
		t.Fatalf("imports:\n%s", out)
	}
	// The effective cost of the golden September is 110.00 + 50.25 + 12.10 + 8.00 USD.
	summary := ok("summary", "--period", month)
	if !regexp.MustCompile(`180\.35`).MatchString(summary) || !strings.Contains(summary, "USD") {
		t.Fatalf("summary of %s:\n%s", month, summary)
	}

	// A second fetch finds no change.
	if out := ok("fetch", "AWS billing"); !strings.Contains(out, "No new data.") {
		t.Fatalf("second fetch:\n%s", out)
	}

	// The deletion of the only import of the month leaves the month empty, so the next fetch reads it again.
	var id string
	for _, line := range strings.Split(ok("imports", "list", "--connection", "AWS billing"), "\n") {
		if strings.Contains(line, "AWS billing, "+monthName(t, month)) {
			id = strings.Fields(line)[0]
		}
	}
	if out := ok("imports", "delete", id); !strings.HasSuffix(out, "The next fetch reads "+monthName(t, month)+" again.\n") {
		t.Fatalf("delete:\n%s", out)
	}
	if out := ok("fetch", "AWS billing"); strings.Contains(out, "No new data.") {
		t.Fatalf("fetch after the deletion:\n%s", out)
	}
}

func monthName(t *testing.T, month string) string {
	t.Helper()
	m, err := time.Parse("2006-01", month)
	if err != nil {
		t.Fatal(err)
	}
	return m.Format("January 2006")
}
