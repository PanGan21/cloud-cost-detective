package awsauth

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func profileSignIn(name string) SignIn { return SignIn{Auth: AuthProfile, Profile: name} }

func wantSignInError(t *testing.T, err error, text, fix string) {
	t.Helper()
	e, ok := domain.AsError(err)
	if !ok || e.Detail != text || e.Fix != fix {
		t.Fatalf("got %v, want %q with the fix %q", err, text, fix)
	}
}

// proxy counts the connections that it accepts and closes them.
func proxy(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var n atomic.Int32
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			n.Add(1)
			c.Close()
		}
	}()
	return "http://" + l.Addr().String(), &n
}

func TestSignInRequestsIgnoreTheProxy(t *testing.T) {
	// 192.0.2.1 is a documentation address. It is not a loopback address, so the proxy variables apply to it.
	fakes.AWSHome(t, "[profile role]\nrole_arn = arn:aws:iam::111122223333:role/Billing\nsource_profile = base\nendpoint_url = https://192.0.2.1\n",
		"[base]\naws_access_key_id = AKIDBASE\naws_secret_access_key = base\n")
	url, accepted := proxy(t)
	t.Setenv("HTTPS_PROXY", url)
	t.Setenv("HTTP_PROXY", url)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://192.0.2.1/", nil)
	if res, err := awshttp.NewBuildableClient().Do(req); err == nil {
		res.Body.Close()
	}
	if accepted.Load() == 0 {
		t.Fatal("the default client of the SDK did not use the proxy, so the test proves nothing")
	}
	accepted.Store(0)

	cfg, err := Load(context.Background(), profileSignIn("role"), "us-east-1")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	// The STS request of the role cannot connect. It must not go through the proxy.
	_ = Retrieve(ctx, cfg, profileSignIn("role"))
	if n := accepted.Load(); n != 0 {
		t.Fatalf("the proxy got %d connections", n)
	}
}

func TestLoadRefusesOtherCredentialSources(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer srv.Close()
	fakes.AWSHome(t, strings.Join([]string{
		"[profile container]", "role_arn = arn:aws:iam::111122223333:role/Billing", "credential_source = EcsContainer",
		"[profile chain]", "role_arn = arn:aws:iam::111122223333:role/Billing", "source_profile = container",
		"[profile login]", "login_session = arn:aws:iam::111122223333:user/ana",
		"[profile webidentity]", "role_arn = arn:aws:iam::111122223333:role/Billing", "web_identity_token_file = /tmp/token",
		"[profile environment]", "role_arn = arn:aws:iam::111122223333:role/Billing", "credential_source = Environment",
		"[profile nokeys]", "region = us-east-1",
	}, "\n"), "")
	// Without credentials in the profile, the SDK reads the container variables. They must not change the connection.
	t.Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI", srv.URL+"/credentials")
	t.Setenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "/credentials")
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIDENVIRONMENT")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "environment")

	for _, p := range []string{"container", "chain", "login", "webidentity", "environment"} {
		_, err := Load(context.Background(), profileSignIn(p), "us-east-1")
		wantSignInError(t, err, "The tool cannot use the credential source of the profile "+p+".",
			"Use a profile with access keys, AWS IAM Identity Center, or credential_process. Or use an access key.")
	}
	_, err := Load(context.Background(), profileSignIn("nokeys"), "us-east-1")
	wantSignInError(t, err, "The profile nokeys has no credentials.", "Run aws configure --profile nokeys, or use an access key.")
	if n := requests.Load(); n != 0 {
		t.Fatalf("the container endpoint got %d requests", n)
	}
}

func TestCredentialProcessHasNoTerminal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test command is a shell script")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "creds.sh")
	text := "#!/bin/sh\necho PROMPT >&2\necho '{\"Version\":1,\"AccessKeyId\":\"AKIDPROCESS\",\"SecretAccessKey\":\"process\"}'\n"
	if err := os.WriteFile(script, []byte(text), 0o700); err != nil {
		t.Fatal(err)
	}
	fakes.AWSHome(t, "[profile process]\ncredential_process = "+script+"\n", "")
	cmd, err := quietCommand(script)(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Stdin != nil || cmd.Stderr != nil {
		t.Fatal("the command must have no input and no error output")
	}

	stderr, err := os.CreateTemp(dir, "stderr")
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stderr
	os.Stderr = stderr
	defer func() { os.Stderr = saved }()
	cfg, err := Load(context.Background(), profileSignIn("process"), "us-east-1")
	if err != nil {
		t.Fatal(err)
	}
	creds, err := cfg.Credentials.Retrieve(context.Background())
	os.Stderr = saved
	if err != nil || creds.AccessKeyID != "AKIDPROCESS" {
		t.Fatalf("got %q, %v", creds.AccessKeyID, err)
	}
	if b, _ := os.ReadFile(stderr.Name()); len(b) != 0 {
		t.Fatalf("the command wrote to the terminal: %q", b)
	}
}

func TestSSOSignInTexts(t *testing.T) {
	home := fakes.AWSHome(t, strings.Join([]string{
		"[profile expired]", "sso_session = old", "sso_account_id = 111122223333", "sso_role_name = Billing",
		"[profile down]", "sso_session = corp", "sso_account_id = 111122223333", "sso_role_name = Billing", "endpoint_url = http://127.0.0.1:1",
		"[sso-session old]", "sso_start_url = https://old.awsapps.com/start", "sso_region = us-east-1",
		"[sso-session corp]", "sso_start_url = https://corp.awsapps.com/start", "sso_region = us-east-1",
	}, "\n"), "")
	cache := filepath.Join(home, ".aws", "sso", "cache")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	sum := sha1.Sum([]byte("corp"))
	token := `{"accessToken":"token","expiresAt":"2099-01-01T00:00:00Z"}`
	if err := os.WriteFile(filepath.Join(cache, hex.EncodeToString(sum[:])+".json"), []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	retrieve := func(profile string) error {
		cfg, err := Load(context.Background(), profileSignIn(profile), "us-east-1")
		if err != nil {
			return err
		}
		return Retrieve(context.Background(), cfg, profileSignIn(profile))
	}
	wantSignInError(t, retrieve("expired"), "The AWS sign-in of the profile expired expired.", "Run aws sso login --profile expired. Then test again.")
	// A valid token with a failed request is not an expired sign-in.
	wantSignInError(t, retrieve("down"), "The AWS sign-in of the profile down failed.", "Run aws sts get-caller-identity --profile down to see the error.")
}
