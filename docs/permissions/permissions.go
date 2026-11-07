// Package permissions holds the minimum read-only access of each connector (section 5.9.11). The executable embeds the files.
package permissions

import (
	"embed"
	"io/fs"
)

//go:embed *.md *.yaml
var files embed.FS

// Files returns the policy files, for example prometheus.md.
func Files() fs.FS { return files }
