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
}

// FetchRequest is the input of one fetch.
//
// From is fetched_to of the connection, zero before the first fetch. To is the start time of the fetch.
// Both are in UTC. The connector calculates its period from them (section 5.9.3, step 1).
type FetchRequest struct {
	From, To time.Time
	State    json.RawMessage // the state that the previous fetch returned
	Dir      string          // a temporary folder in the workspace for the files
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
	Path string
	Rows int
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
