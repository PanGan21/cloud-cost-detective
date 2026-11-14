//go:build !fakecloud

package azurecostapi

import (
	"log/slog"
	"testing"
)

func TestReleaseBuildIgnoresTheFakeCloud(t *testing.T) {
	t.Setenv("CCD_FAKE_CLOUD_URL", "http://127.0.0.1:1")
	if got := New(slog.Default()).endpoint; got.String() != "https://management.azure.com" {
		t.Fatalf("got %s", got.String())
	}
}
