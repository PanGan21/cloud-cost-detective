// Package connector is the Go SDK for connector programs (section 5.11.8). A program implements Connector and
// calls Serve in its main function:
//
//	func main() { connector.Serve(myConnector{}) }
//
// The tool starts the program with hashicorp/go-plugin and calls it over gRPC (section 5.11.6).
package connector

import (
	"context"
	"encoding/json"
	"time"

	"github.com/hashicorp/go-plugin"
)

// Handshake is the go-plugin handshake of a connector program. The tool uses the same values.
var Handshake = plugin.HandshakeConfig{
	ProtocolVersion:  1,
	MagicCookieKey:   "CCD_PLUGIN",
	MagicCookieValue: "ccd-connector-program-v1",
}

// PluginName is the name of the plugin that a program serves.
const PluginName = "connector"

// Connector is the work of a connector program.
type Connector interface {
	Info(ctx context.Context) (Info, error)
	Test(ctx context.Context, req TestRequest) (TestResult, error)
	Fetch(ctx context.Context, req FetchRequest) (FetchResult, error)
}

// Info describes the program and its fields.
type Info struct {
	Name        string // the name in the UI, for example "CMDB"
	Description string // one line, for example "Servers and volumes from the CMDB"
	Fields      []Field
	TargetField string // the field whose value is the place of a connection
	// DefaultIntervalHours is the interval of a new connection: 0 to 168.
	DefaultIntervalHours int
}

// Field is one field of the config of a connection.
type Field struct {
	Name  string // for example "path"
	Label string // for example "File"
	Type  string // text, url, path, select, number, list, or secret
	// Default is the value of a missing key: a string, a list of strings, or a whole number. A secret has none.
	Default  any
	Help     string
	Required bool
	Options  []string // the values of a select field
	Min, Max int      // the range of a number field
}

// TestRequest is the config and the secret of the connection to test.
type TestRequest struct {
	Config json.RawMessage
	Secret string
}

// TestResult has one line for each check.
type TestResult struct {
	Lines []TestLine
}

// TestLine is the result of one check.
type TestLine struct {
	State     string // passed, warning, or failed
	Text      string
	Fix       string
	Field     string // the field that a failed check names, or empty
	Transient bool   // true for a failure that can pass at the next try
}

// FetchRequest is the input of one fetch.
type FetchRequest struct {
	Config json.RawMessage
	Secret string
	From   time.Time       // fetched_to of the connection, zero before the first fetch
	To     time.Time       // the start time of the fetch
	State  json.RawMessage // the state of the previous fetch
	Dir    string          // the absolute path of the folder for the files
}

// FetchResult is the output of one fetch.
type FetchResult struct {
	Files     []SourceFile
	State     json.RawMessage // the state for the next fetch, at most 1 MB of JSON
	Notes     []string
	FetchedTo time.Time // zero for a program with no days
}

// SourceFile is one gzip CSV file in the generic format of its kind.
type SourceFile struct {
	Kind string // billing, metrics, or inventory
	Path string // relative to Dir
	Rows int64  // -1 when the program does not count the rows
}

// Serve serves the connector. The tool starts the program, so Serve returns only when the tool stops it.
func Serve(c Connector) {
	plugin.Serve(&plugin.ServeConfig{
		HandshakeConfig: Handshake,
		Plugins:         plugin.PluginSet{PluginName: &GRPCPlugin{Impl: c}},
		GRPCServer:      plugin.DefaultGRPCServer,
	})
}
