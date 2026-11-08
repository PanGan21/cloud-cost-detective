package connectors

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RemoveFetchFolders deletes the temporary folders of fetches in the workspace folder dir. A fetch that stopped with
// its process leaves its folder. Only the process that holds the workspace lock runs fetches, so call it after the
// lock and before the first fetch.
func RemoveFetchFolders(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read the workspace folder: %w", err)
	}
	var errs []error
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), ".fetch-") {
			errs = append(errs, os.RemoveAll(filepath.Join(dir, e.Name())))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("delete the temporary files of an earlier fetch: %w. Delete the folders .fetch-* in %s, then try again", err, dir)
	}
	return nil
}
