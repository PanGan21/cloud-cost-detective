package connectors

import (
	"os"
	"path/filepath"
	"testing"
)

// The folders of fetches that stopped with their process go. Other files and folders stay.
func TestRemoveFetchFolders(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "work [1]")
	stale := filepath.Join(dir, ".fetch-123")
	keep := []string{filepath.Join(dir, "archive"), filepath.Join(dir, ".fetch-file")}
	if err := os.MkdirAll(stale, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stale, "prometheus.metrics.csv.gz"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(keep[0], 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep[1], nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RemoveFetchFolders(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("the fetch folder stays: %v", err)
	}
	for _, p := range keep {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
}
