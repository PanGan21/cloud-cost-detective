package fakes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// AWSHome makes the AWS sign-in of a test read only test files (section 10.4, item 14). It sets HOME,
// AWS_CONFIG_FILE, and AWS_SHARED_CREDENTIALS_FILE to files in a test folder with the texts config and credentials,
// and clears the other AWS variables and the variables of the other clouds. It returns the folder.
func AWSHome(t testing.TB, config, credentials string) string {
	t.Helper()
	dir := t.TempDir()
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "AWS_") || strings.HasPrefix(name, "AZURE_") || strings.HasPrefix(name, "CLOUDSDK_") || name == "GOOGLE_APPLICATION_CREDENTIALS" {
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	files := map[string]string{"config": config, "credentials": credentials}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	return dir
}
