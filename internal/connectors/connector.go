// Package connectors holds the connections, the fetch, the schedule, and the
// operation guard of the built-in connectors (section 5.9).
package connectors

import (
	"context"
	"encoding/json"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Connector reads an external system and writes files in the generic formats (section 5.9.1).
type Connector interface {
	ID() string                     // for example "prometheus"
	Permissions() []string          // the read permissions in plain words, shown to the user
	AllowedOperations() []Operation // the only operations that the guard permits
	Produces() []domain.ImportKind  // the kinds of the files that a fetch writes
	Test(ctx context.Context, c Connection) (TestResult, error)
	Fetch(ctx context.Context, c Connection, req FetchRequest) (FetchResult, error)
}

// Connection is one saved configuration of a connector, with its secret from the secret store.
type Connection struct {
	ID        string
	Connector string
	Name      string
	Config    json.RawMessage // the fields of the connector, never a secret
	Secret    string          // empty when the connection has no secret
	// Others returns the other connections that are not deleted, for the checks "Same export", "Same table", and
	// "Same account" of a test (sections 5.12.5 to 5.12.7 and 5.12.11). The service always sets it.
	Others func(ctx context.Context) ([]Other, error)
}

// Other is another connection that is not deleted.
type Other struct {
	ID        string
	Connector string // for example "aws_export"
	Name      string
	Config    json.RawMessage
	// Accounts are the billing account IDs of the active cost records of its imports, sorted.
	Accounts []string
}

// FetchRequest is the input of one fetch.
//
// From is fetched_to of the connection, zero before the first fetch. To is the start time of the fetch.
// Both are in UTC. The connector calculates its period from them (section 5.9.3, step 1).
type FetchRequest struct {
	From, To time.Time
	State    json.RawMessage // the state that the previous fetch returned
	Dir      string          // a temporary folder in the workspace for the files
	// Holder names the other import that holds a source partition, for example "the connection AWS billing" or
	// "the file billing-sep.csv". It is "" when no other import has active records in the partition. A quick start
	// skips a held month (section 5.12.11). The fetch always sets it.
	Holder func(ctx context.Context, provider, account string, month time.Time) (string, error)
	// Progress shows a job message, for example "Reading AWS billing export: September 2026, file 3 of 12"
	// (section 5.12.3, step 2). The fetch always sets it.
	Progress func(message string)
}

// FetchResult is the output of one fetch.
type FetchResult struct {
	Files []SourceFile    // one gzip CSV file for each kind, in Dir
	State json.RawMessage // the state for the next fetch
	Notes []string        // information lines for the fetch summary
	// FetchedTo is the end of the last whole day that the files hold. It is zero for a connector with no days.
	// It is before req.To when a limit stopped the read phase (section 5.9.3, "Days and limits").
	FetchedTo time.Time
	// From is the start of the period that the connector read, for the fetch summary. Zero means req.From.
	From time.Time
}

// SourceFile is one file that a fetch wrote.
type SourceFile struct {
	Kind domain.ImportKind
	Path string // a file, or a folder with the files of one billing month
	Rows int    // -1 when the connector does not count the rows
	// The billing connectors set these fields (section 5.12.3). An M6 connector leaves them empty.
	Profile  string    // the ID of a built-in profile
	TimeZone string    // the source time zone
	Month    time.Time // the first day of the billing month that the import replaces in full
}

// TestState is the state of one line of a test result.
type TestState string

const (
	TestPassed  TestState = "passed"
	TestWarning TestState = "warning"
	TestFailed  TestState = "failed"
)

func (TestState) Values() []TestState { return []TestState{TestPassed, TestWarning, TestFailed} }

// TestLine is the result of one check of a test (section 5.9.2).
type TestLine struct {
	State TestState
	Text  string
	Fix   string // empty when the check passed
	// Field is the field of the config that a failed check names, for example "bucket", or "secret" for the secret.
	// The CLI then gives the command that sets it as the fix (section 9). Empty for other checks.
	Field string
	// Value is the value of Field that the fix names, for example the account of the export. The CLI then puts it in
	// the command. Empty when the fix names no value.
	Value string
	// Transient is true for a failure that can pass at the next try, for example a 5xx answer (section 5.9.2).
	Transient bool
}

// TestResult has one line for each check.
type TestResult struct {
	Lines []TestLine
}

// Ready reports whether the result has no failed line.
func (r TestResult) Ready() bool {
	for _, l := range r.Lines {
		if l.State == TestFailed {
			return false
		}
	}
	return true
}
