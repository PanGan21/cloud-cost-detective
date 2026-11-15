package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Job is a long task that runs in the background (section 5.10).
type Job struct {
	ID         string           `json:"id"`
	Kind       domain.JobKind   `json:"kind"`
	Status     domain.JobStatus `json:"status"`
	Progress   int              `json:"progress" minimum:"0" maximum:"100" doc:"Percent done."`
	Message    string           `json:"message" doc:"The current step for the user, for example \"Importing billing-sep.csv\"."`
	ImportID   string           `json:"import_id,omitempty" doc:"The import that the job works on. The sample import job sets it when it creates the import."`
	CreatedAt  time.Time        `json:"created_at"`
	StartedAt  *time.Time       `json:"started_at,omitempty"`
	FinishedAt *time.Time       `json:"finished_at,omitempty"`
	Error      *JobError        `json:"error,omitempty" doc:"Why the job failed. Only when the status is failed."`
	NextJobID  string           `json:"next_job_id,omitempty" doc:"The job that this job started when it ended, for example the analysis run after an import commit."`
	AIAnswer   *AnswerResult    `json:"ai_answer,omitempty" doc:"The answer of an ai_answer job. Only when the status is succeeded or failed and the question reached the AI provider."`
	Summary    string           `json:"summary,omitempty" doc:"What a sample_import job added, in plain words, for example \"Added the sample metrics and inventory. The billing sample is already in the workspace.\" For an import_delete job, the months that the next fetch of a connection reads again, for example \"The next fetch reads September 2026 again.\" Only when the status is succeeded."`
	FetchRunID string           `json:"fetch_run_id,omitempty" doc:"The fetch of a connector_fetch job. GET /connections/{id}/fetches lists it."`
}

// JobError tells the user why a job failed and how to fix it.
type JobError struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// JobAccepted is the answer of each operation that starts a job.
type JobAccepted struct {
	Job Job `json:"job"`
}

// JobList is the list of jobs, newest first.
type JobList struct {
	Jobs []Job `json:"jobs"`
}

type jobPath struct {
	ID string `path:"id" doc:"The job ID."`
}

type listJobsInput struct {
	Status []domain.JobStatus `query:"status" doc:"Only jobs with one of these statuses. Empty gives all jobs."`
	Limit  int                `query:"limit" default:"50" minimum:"1" maximum:"500"`
}

type jobListOutput struct{ Body JobList }
type jobOutput struct{ Body Job }

// jobAcceptedOutput adds the Location header of the new job.
type jobAcceptedOutput struct {
	Location string `header:"Location" doc:"The path of the job."`
	Body     JobAccepted
}

func registerJobs(api huma.API, s *server) {
	huma.Register(api, operation(http.MethodGet, "/jobs", "list-jobs", "Jobs",
		"List jobs",
		"Jobs, newest first.", []int{http.StatusUnprocessableEntity}),
		s.listJobs)
	huma.Register(api, operation(http.MethodGet, "/jobs/{id}", "get-job", "Jobs",
		"Get a job",
		"The status and the progress of one job.", []int{http.StatusNotFound}),
		s.getJob)
	huma.Register(api, jobEventsOperation(api),
		s.streamJobEvents)
	huma.Register(api, operation(http.MethodPost, "/jobs/{id}/cancel", "cancel-job", "Jobs",
		"Cancel a job",
		"Asks the job to stop. A cancelled job writes nothing. The answer is the job, which can still run for a short time.", []int{http.StatusNotFound, http.StatusConflict}),
		s.cancelJob)
}

// jobEventsOperation documents the server-sent events stream of one job.
func jobEventsOperation(api huma.API) huma.Operation {
	op := operation(http.MethodGet, "/jobs/{id}/events", "stream-job-events", "Jobs",
		"Follow a job",
		"A text/event-stream. Each event has the name \"job\" and the job as JSON data. The server sends an event at each change of status, progress, or message, and ends the stream after the job is done.",
		[]int{http.StatusNotFound})
	data := api.OpenAPI().Components.Schemas.Schema(reflect.TypeFor[Job](), true, "Job")
	op.Responses = map[string]*huma.Response{
		"200": {
			Description: "Server-sent events. Each event is \"event: job\" and \"data: <Job JSON>\".",
			Content:     map[string]*huma.MediaType{"text/event-stream": {Schema: data}},
		},
	}
	return op
}

func jobOf(j storage.Job) Job {
	out := Job{
		ID: j.ID, Kind: j.Kind, Status: j.Status, Progress: j.Progress, Message: j.Message, ImportID: j.ImportID,
		CreatedAt: j.CreatedAt, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt, NextJobID: j.NextJobID,
	}
	if j.Error != nil {
		out.Error = &JobError{Title: j.Error.Title, Detail: j.Error.Detail, Fix: j.Error.Fix}
	}
	if j.Kind == domain.JobAIAnswer && len(j.Result) > 0 {
		var answer AnswerResult
		if err := json.Unmarshal(j.Result, &answer); err != nil {
			out.Error = &JobError{Title: "Result not readable", Detail: "The server cannot read the answer of the job: " + err.Error() + ".", Fix: "Ask the question again."}
			return out
		}
		out.AIAnswer = &answer
	}
	if (j.Kind == domain.JobSampleImport || j.Kind == domain.JobImportDelete) && len(j.Result) > 0 {
		// The summary is only text for the user. The job itself succeeded, so a result that the server cannot read
		// gives no summary and a line in the log, not a failed job.
		if err := json.Unmarshal(j.Result, &out.Summary); err != nil {
			slog.Warn("read the summary of a job", "job", j.ID, "kind", j.Kind, "error", err)
		}
	}
	if j.Kind == domain.JobConnectorFetch && len(j.Result) > 0 {
		var result connectors.FetchJobResult
		if err := json.Unmarshal(j.Result, &result); err != nil {
			slog.Warn("read the result of a fetch job", "job", j.ID, "error", err)
		}
		out.FetchRunID = result.FetchRunID
	}
	return out
}

func accepted202(j storage.Job) *jobAcceptedOutput {
	return &jobAcceptedOutput{Location: Prefix + "/jobs/" + j.ID, Body: JobAccepted{Job: jobOf(j)}}
}

func (s *server) listJobs(ctx context.Context, in *listJobsInput) (*jobListOutput, error) {
	list, err := s.Jobs.List(ctx, in.Status, in.Limit)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &jobListOutput{Body: JobList{Jobs: make([]Job, len(list))}}
	for i, j := range list {
		out.Body.Jobs[i] = jobOf(j)
	}
	return out, nil
}

func (s *server) getJob(ctx context.Context, in *jobPath) (*jobOutput, error) {
	j, err := s.Jobs.Get(ctx, in.ID)
	if err != nil {
		return nil, problemOf(err)
	}
	return &jobOutput{Body: jobOf(j)}, nil
}

func (s *server) cancelJob(ctx context.Context, in *jobPath) (*jobOutput, error) {
	j, err := s.Jobs.Cancel(ctx, in.ID)
	if err != nil {
		return nil, problemOf(err)
	}
	return &jobOutput{Body: jobOf(j)}, nil
}

// streamJobEvents sends the job as a server-sent event at each change and
// ends the stream after the job is done.
func (s *server) streamJobEvents(ctx context.Context, in *jobPath) (*huma.StreamResponse, error) {
	events, stop, err := s.Jobs.Subscribe(ctx, in.ID)
	if err != nil {
		return nil, problemOf(err)
	}
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		defer stop()
		hctx.SetHeader("Content-Type", "text/event-stream")
		hctx.SetHeader("Cache-Control", "no-cache")
		w := hctx.BodyWriter()
		flusher, _ := w.(http.Flusher)
		for {
			select {
			case j, ok := <-events:
				if !ok {
					return
				}
				data, err := json.Marshal(jobOf(j))
				if err != nil {
					return
				}
				if _, err := fmt.Fprintf(w, "event: job\ndata: %s\n\n", data); err != nil {
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
			case <-hctx.Context().Done():
				return
			}
		}
	}}, nil
}
