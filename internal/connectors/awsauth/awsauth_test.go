package awsauth

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors/retry"
)

func TestProfiles(t *testing.T) {
	dir := t.TempDir()
	config := "[default]\nregion = us-east-1\n[profile prod]\n[ profile dev ]\n[sso-session corp]\n[services s3]\n"
	credentials := "[default]\n[ci]\n[prod]\n"
	for name, text := range map[string]string{"config": config, "credentials": credentials} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	if got := Profiles(); !slices.Equal(got, []string{"ci", "default", "dev", "prod"}) {
		t.Fatalf("profiles %v", got)
	}
}

func TestPauseLimit(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow-start" {
			<-release
			return
		}
		w.Header().Set("Content-Length", "10")
		_, _ = w.Write([]byte("12345"))
		w.(http.Flusher).Flush()
		<-release
	}))
	defer srv.Close()
	defer close(release)
	client := HTTPClient(func(next http.RoundTripper) http.RoundTripper { return next }, 100*time.Millisecond)

	if _, err := client.Get(srv.URL + "/slow-start"); !errors.Is(err, ErrPause) {
		t.Fatalf("first byte: want ErrPause, got %v", err)
	}
	res, err := client.Get(srv.URL + "/pause")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if _, err := io.ReadAll(res.Body); !errors.Is(err, ErrPause) {
		t.Fatalf("pause: want ErrPause, got %v", err)
	}
}

func TestLimitBody(t *testing.T) {
	res := &http.Response{Body: io.NopCloser(strings.NewReader("123456"))}
	LimitBody(res, 5)
	if _, err := io.ReadAll(res.Body); !errors.Is(err, retry.ErrTooLarge) {
		t.Fatalf("want ErrTooLarge, got %v", err)
	}
	res = &http.Response{Body: io.NopCloser(strings.NewReader("12345"))}
	LimitBody(res, 5)
	if b, err := io.ReadAll(res.Body); err != nil || string(b) != "12345" {
		t.Fatalf("got %q, %v", b, err)
	}
}

func TestRetryerWaits(t *testing.T) {
	r := Retryer([]time.Duration{time.Second, 4 * time.Second})
	if r.MaxAttempts() != 3 {
		t.Fatalf("attempts %d", r.MaxAttempts())
	}
	for attempt, want := range map[int]time.Duration{1: time.Second, 2: 4 * time.Second} {
		if got, _ := r.RetryDelay(attempt, errors.New("x")); got != want {
			t.Fatalf("attempt %d: wait %v", attempt, got)
		}
	}
	if Retryer(nil).MaxAttempts() != 1 {
		t.Fatal("no waits must send the request one time")
	}
}
