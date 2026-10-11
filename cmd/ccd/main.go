// Command ccd is Cloud Cost Detective: the local server and the CLI.
package main

import (
	"fmt"
	"os"
	// The executable must read IANA time zones on computers with no zoneinfo files, for example a container.
	_ "time/tzdata"
)

// version is set at build time with -ldflags "-X main.version=<version>".
var version = "dev"

func main() {
	err := newRootCommand().Execute()
	if err == nil {
		return
	}
	fmt.Fprintln(os.Stderr, "Error:", err)
	os.Exit(exitCode(err))
}
