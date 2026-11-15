package awsauth

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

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

// dials replaces the dial function of the sign-in client. It keeps each address and opens no connection, so that no
// request goes to AWS.
func dials(t *testing.T) func() []string {
	t.Helper()
	var mu sync.Mutex
	var addresses []string
	old := signInDial
	signInDial = func(_ context.Context, _, address string) (net.Conn, error) {
		mu.Lock()
		defer mu.Unlock()
		addresses = append(addresses, address)
		return nil, errors.New("no network in tests")
	}
	t.Cleanup(func() { signInDial = old })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(addresses)
	}
}

// wantOnlyAWS fails when a sign-in request went to an address other than the AWS address of the service.
func wantOnlyAWS(t *testing.T, got []string, want string) {
	t.Helper()
	if len(got) == 0 {
		t.Fatal("no sign-in request, so the test proves nothing")
	}
	for _, a := range got {
		if a != want {
			t.Fatalf("a sign-in request went to %s, want %s", a, want)
		}
	}
}

func TestSignInRequestsIgnoreTheProxy(t *testing.T) {
	fakes.AWSHome(t, "[profile role]\nrole_arn = arn:aws:iam::111122223333:role/Billing\nsource_profile = base\n",
		"[base]\naws_access_key_id = AKIDBASE\naws_secret_access_key = base\n")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:9")
	got := dials(t)

	cfg, err := Load(context.Background(), profileSignIn("role"), "us-east-1")
	if err != nil {
		t.Fatal(err)
	}
	_ = Retrieve(context.Background(), cfg, profileSignIn("role"))
	wantOnlyAWS(t, got(), "sts.us-east-1.amazonaws.com:443")
}

// TestSignInRequestsIgnoreTheEndpointSettings shows that endpoint_url and the AWS_ENDPOINT_URL variables do not send
// the requests of STS, SSO, or SSO OIDC to another address.
func TestSignInRequestsIgnoreTheEndpointSettings(t *testing.T) {
	var requests atomic.Int32
	sink := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer sink.Close()
	home := fakes.AWSHome(t, strings.Join([]string{
		"[profile role]", "role_arn = arn:aws:iam::111122223333:role/Billing", "source_profile = base", "endpoint_url = " + sink.URL,
		"[profile base]", "endpoint_url = " + sink.URL,
		"[profile sso]", "sso_session = corp", "sso_account_id = 111122223333", "sso_role_name = Billing", "endpoint_url = " + sink.URL,
		"[profile refresh]", "sso_session = old", "sso_account_id = 111122223333", "sso_role_name = Billing", "endpoint_url = " + sink.URL,
		"[sso-session corp]", "sso_start_url = https://corp.awsapps.com/start", "sso_region = us-east-1",
		"[sso-session old]", "sso_start_url = https://old.awsapps.com/start", "sso_region = us-east-1",
	}, "\n"), "[base]\naws_access_key_id = AKIDBASE\naws_secret_access_key = base\n")
	writeToken(t, home, "corp", `{"accessToken":"token","expiresAt":"2099-01-01T00:00:00Z"}`)
	// An expired token with a refresh token makes the SDK call CreateToken of SSO OIDC.
	writeToken(t, home, "old", `{"accessToken":"token","expiresAt":"2000-01-01T00:00:00Z","refreshToken":"refresh",`+
		`"clientId":"client","clientSecret":"secret","registrationExpiresAt":"2099-01-01T00:00:00Z","region":"us-east-1","startUrl":"https://old.awsapps.com/start"}`)
	for _, name := range []string{"AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_STS", "AWS_ENDPOINT_URL_SSO", "AWS_ENDPOINT_URL_SSO_OIDC"} {
		t.Setenv(name, sink.URL)
	}
	cases := []struct{ profile, host string }{
		{"role", "sts.us-east-1.amazonaws.com:443"},
		{"sso", "portal.sso.us-east-1.amazonaws.com:443"},
		{"refresh", "oidc.us-east-1.amazonaws.com:443"},
	}
	for _, tc := range cases {
		got := dials(t)
		cfg, err := Load(context.Background(), profileSignIn(tc.profile), "us-east-1")
		if err != nil {
			t.Fatal(err)
		}
		_ = Retrieve(context.Background(), cfg, profileSignIn(tc.profile))
		wantOnlyAWS(t, got(), tc.host)
	}
	if n := requests.Load(); n != 0 {
		t.Fatalf("the sink got %d requests", n)
	}
}

func writeToken(t *testing.T, home, session, token string) {
	t.Helper()
	cache := filepath.Join(home, ".aws", "sso", "cache")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	sum := sha1.Sum([]byte(session))
	if err := os.WriteFile(filepath.Join(cache, hex.EncodeToString(sum[:])+".json"), []byte(token), 0o600); err != nil {
		t.Fatal(err)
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
		"[profile down]", "sso_session = corp", "sso_account_id = 111122223333", "sso_role_name = Billing",
		"[sso-session old]", "sso_start_url = https://old.awsapps.com/start", "sso_region = us-east-1",
		"[sso-session corp]", "sso_start_url = https://corp.awsapps.com/start", "sso_region = us-east-1",
	}, "\n"), "")
	writeToken(t, home, "corp", `{"accessToken":"token","expiresAt":"2099-01-01T00:00:00Z"}`)
	dials(t)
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
