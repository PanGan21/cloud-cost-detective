// Package permissions holds the minimum read-only access of each connector (sections 5.9.11 and 5.12.10). The executable embeds the files.
package permissions

import (
	"embed"
	"io/fs"
)

//go:embed *.md *.yaml *.json
var files embed.FS

// Files returns the policy files, for example prometheus.md.
func Files() fs.FS { return files }
