package azurecli

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
)

func calls(t *testing.T, file string) []string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func TestTokenRunsAzOnceWhileValid(t *testing.T) {
	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	file := fakes.AzureCLI(t, false, now.Add(time.Hour))
	s := New(Storage)
	s.now = func() time.Time { return now }
	for range 2 {
		tok, err := s.Token(context.Background())
		if err != nil || tok != fakes.AzureToken {
			t.Fatalf("token %q, %v", tok, err)
		}
	}
	got := calls(t, file)
	if len(got) != 1 || got[0] != "account get-access-token --resource https://storage.azure.com/ --output json" {
		t.Fatalf("az calls: %q", got)
	}
	// 4 minutes before the expiry, the source runs az again.
	s.now = func() time.Time { return now.Add(56 * time.Minute) }
	if _, err := s.Token(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := calls(t, file); len(got) != 2 {
		t.Fatalf("want a new token 4 minutes before the expiry, got %d calls", len(got))
	}
}

func TestManagementResource(t *testing.T) {
	file := fakes.AzureCLI(t, false, time.Now().Add(time.Hour))
	if _, err := New(Management).Token(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := calls(t, file); got[0] != "account get-access-token --resource https://management.azure.com/ --output json" {
		t.Fatalf("az calls: %q", got)
	}
}

func TestNotInstalled(t *testing.T) {
	fakes.NoAzureCLI(t)
	if _, err := New(Storage).Token(context.Background()); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("got %v", err)
	}
}

func TestFailedCommandHidesItsOutput(t *testing.T) {
	fakes.AzureCLI(t, true, time.Time{})
	_, err := New(Storage).Token(context.Background())
	if !errors.Is(err, ErrNoToken) || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "AADSTS") {
		t.Fatalf("got %v", err)
	}
}

func TestParse(t *testing.T) {
	local := time.Date(2026, 11, 14, 13, 0, 0, 0, time.Local)
	cases := []struct {
		name, json string
		want       time.Time
		ok         bool
	}{
		{"expires_on as a number", `{"accessToken":"a","expires_on":1794650400,"expiresOn":"2000-01-01 00:00:00.000000"}`, time.Unix(1794650400, 0), true},
		{"expires_on as a text", `{"accessToken":"a","expires_on":"1794650400"}`, time.Unix(1794650400, 0), true},
		{"only expiresOn", `{"accessToken":"a","expiresOn":"2026-11-14 13:00:00.000000"}`, local, true},
		{"no expiry", `{"accessToken":"a"}`, time.Time{}, false},
		{"no token", `{"expires_on":1794650400}`, time.Time{}, false},
		{"not JSON", `ERROR: Please run 'az login'`, time.Time{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, got, err := parse([]byte(c.json))
			if (err == nil) != c.ok || (c.ok && !got.Equal(c.want)) {
				t.Fatalf("got %v, %v", got, err)
			}
		})
	}
}
