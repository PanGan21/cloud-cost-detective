// Command ccd is Cloud Cost Detective: the local server and the CLI.
package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	// The executable must read IANA time zones on computers with no zoneinfo files, for example a container.
	_ "time/tzdata"
)

// version gets its value at build time from -ldflags "-X main.version=<version>".
var version = "dev"

func main() {
	err := newRootCommand().Execute()
	if err == nil {
		return
	}
	fmt.Fprintln(os.Stderr, "Error:", errorText(err))
	os.Exit(exitCode(err))
}

// errorText is the message of an error. The commands write sentences, so their errors get a final full stop.
// The usage errors of cobra, such as "unknown flag: --limit", stay as cobra writes them.
func errorText(err error) string {
	text := strings.TrimSpace(err.Error())
	var own commandError
	if !errors.As(err, &own) || text == "" || strings.HasSuffix(text, ".") || strings.HasSuffix(text, "?") || strings.HasSuffix(text, "!") {
		return text
	}
	return text + "."
}
