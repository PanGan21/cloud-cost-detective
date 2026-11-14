package domain

import "slices"

// JobStatus is the state of a job (section 5.10).
type JobStatus string

const (
	JobQueued    JobStatus = "queued"
	JobRunning   JobStatus = "running"
	JobSucceeded JobStatus = "succeeded"
	JobFailed    JobStatus = "failed"
	JobCancelled JobStatus = "cancelled"
)

func (JobStatus) Values() []JobStatus {
	return []JobStatus{JobQueued, JobRunning, JobSucceeded, JobFailed, JobCancelled}
}
func (s JobStatus) Valid() bool { return slices.Contains(s.Values(), s) }

// Done reports whether the job has stopped and its status cannot change again.
func (s JobStatus) Done() bool {
	return s == JobSucceeded || s == JobFailed || s == JobCancelled
}

// JobKind is the task that a job does.
type JobKind string

const (
	JobImportValidate JobKind = "import_validate"
	JobImportCommit   JobKind = "import_commit"
	JobImportDelete   JobKind = "import_delete"
	JobSampleImport   JobKind = "sample_import"
	JobAnalysisRun    JobKind = "analysis_run"
	// JobAIAnswer is one question to the AI assistant. It writes no data. But it waits in the
	// same queue as the write jobs, so that all evidence of the question is from one data state.
	JobAIAnswer JobKind = "ai_answer"
	// JobConnectorFetch is one fetch of a connection (section 5.9.3). Only its import phase waits for the write slot.
	JobConnectorFetch JobKind = "connector_fetch"
)

func (JobKind) Values() []JobKind {
	return []JobKind{JobImportValidate, JobImportCommit, JobImportDelete, JobSampleImport, JobAnalysisRun, JobAIAnswer, JobConnectorFetch}
}
func (k JobKind) Valid() bool { return slices.Contains(k.Values(), k) }

// ImportState is the state of an import (section 5.1.2).
type ImportState string

const (
	ImportReceived   ImportState = "received"
	ImportMapped     ImportState = "mapped"
	ImportValidated  ImportState = "validated"
	ImportCommitting ImportState = "committing"
	ImportCommitted  ImportState = "committed"
	ImportFailed     ImportState = "failed"
	ImportCancelled  ImportState = "cancelled"
	ImportDeleted    ImportState = "deleted"
)

func (ImportState) Values() []ImportState {
	return []ImportState{
		ImportReceived, ImportMapped, ImportValidated, ImportCommitting,
		ImportCommitted, ImportFailed, ImportCancelled, ImportDeleted,
	}
}
func (s ImportState) Valid() bool { return slices.Contains(s.Values(), s) }

// importMoves lists the allowed state changes. It also has three changes that
// the diagram in section 5.1.2 does not show. A mapped or validated import can
// get a new mapping (section 5.1.6). A new file type gives a new proposal, so
// the import is received again (section 5.1.8). A cancelled commit job writes
// nothing and cancels the import (section 5.10).
var importMoves = map[ImportState][]ImportState{
	ImportReceived:   {ImportReceived, ImportMapped, ImportCancelled},
	ImportMapped:     {ImportReceived, ImportMapped, ImportValidated, ImportCancelled},
	ImportValidated:  {ImportReceived, ImportMapped, ImportCommitting, ImportCancelled},
	ImportCommitting: {ImportCommitted, ImportFailed, ImportCancelled},
	ImportCommitted:  {ImportDeleted},
}

// CanMoveTo reports whether an import in state s can change to state next.
func (s ImportState) CanMoveTo(next ImportState) bool {
	return slices.Contains(importMoves[s], next)
}

// ConflictChoice is the user decision for rows that conflict with active records (section 5.1.7).
type ConflictChoice string

const (
	ConflictReplace ConflictChoice = "replace"
	ConflictSkip    ConflictChoice = "skip"
	ConflictCancel  ConflictChoice = "cancel"
	// ConflictReplaceAll replaces each source partition that the import has rows for, also with no conflict. Only a
	// fetch of a billing connection or a quick start uses it, so Values does not have it and the API does not accept it.
	ConflictReplaceAll ConflictChoice = "replace_all"
)

func (ConflictChoice) Values() []ConflictChoice {
	return []ConflictChoice{ConflictReplace, ConflictSkip, ConflictCancel}
}
func (c ConflictChoice) Valid() bool { return slices.Contains(c.Values(), c) }

// InputMethod is how a source file reached the tool.
type InputMethod string

const (
	InputUpload InputMethod = "upload"
	InputPath   InputMethod = "path"
	InputSample InputMethod = "sample"
	// InputConnector is a file that a fetch of a connection wrote (section 5.9.3).
	InputConnector InputMethod = "connector"
)

func (InputMethod) Values() []InputMethod {
	return []InputMethod{InputUpload, InputPath, InputSample, InputConnector}
}
func (m InputMethod) Valid() bool { return slices.Contains(m.Values(), m) }
