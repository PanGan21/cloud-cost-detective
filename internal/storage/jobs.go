package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Job is one row of the job table.
type Job struct {
	ID         string
	Kind       domain.JobKind
	Status     domain.JobStatus
	Progress   int
	Message    string
	ImportID   string
	CreatedAt  time.Time
	StartedAt  *time.Time
	FinishedAt *time.Time
	Error      *JobError
	// NextJobID is the job that this job started when it ended, for example the analysis run after an import.
	NextJobID string
	// Result is the result of the job as JSON, for example the answer of an ai_answer job. Most jobs have none.
	Result json.RawMessage
}

// JobError tells why a job failed. The job table keeps it in the result column.
type JobError struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

type jobResult struct {
	Error     *JobError       `json:"error,omitempty"`
	NextJobID string          `json:"next_job_id,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
}

// jobColumns end with a flag that hides the answer of an ai_answer job whose AI log row is deleted.
const jobColumns = `id, kind, status, progress, message, COALESCE(import_id, ''), created_at, started_at, finished_at, CAST(result AS VARCHAR),
	kind = 'ai_answer' AND NOT EXISTS (SELECT 1 FROM ai_log l WHERE l.id = json_extract_string(job.result, '$.result.log_id') AND l.deleted_at IS NULL)`

func scanJob(r rowScanner) (Job, error) {
	var j Job
	var kind, status string
	var started, finished sql.NullTime
	var result sql.NullString
	var hideAnswer bool
	if err := r.Scan(&j.ID, &kind, &status, &j.Progress, &j.Message, &j.ImportID, &j.CreatedAt, &started, &finished, &result, &hideAnswer); err != nil {
		return Job{}, err
	}
	j.Kind, j.Status = domain.JobKind(kind), domain.JobStatus(status)
	if started.Valid {
		j.StartedAt = &started.Time
	}
	if finished.Valid {
		j.FinishedAt = &finished.Time
	}
	if result.Valid {
		var res jobResult
		if err := json.Unmarshal([]byte(result.String), &res); err != nil {
			return Job{}, fmt.Errorf("read job %s: %w", j.ID, err)
		}
		j.Error, j.NextJobID, j.Result = res.Error, res.NextJobID, res.Result
		if hideAnswer {
			j.Result = nil
		}
	}
	return j, nil
}

// SaveJob writes the job, as a new row or over the row with the same ID.
func (s *Store) SaveJob(ctx context.Context, j Job) error {
	result, err := jsonText(jobResult{Error: j.Error, NextJobID: j.NextJobID, Result: j.Result})
	if err != nil {
		return fmt.Errorf("save job %s: %w", j.ID, err)
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM job WHERE id = ?", j.ID); err != nil {
			return fmt.Errorf("save job %s: %w", j.ID, err)
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO job VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, CAST(? AS JSON))",
			j.ID, string(j.Kind), string(j.Status), j.Progress, j.Message, nullString(j.ImportID),
			j.CreatedAt, timeValue(j.StartedAt), timeValue(j.FinishedAt), result)
		if err != nil {
			return fmt.Errorf("save job %s: %w", j.ID, err)
		}
		return nil
	})
}

func timeValue(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC()
}

// GetJob returns one job, or ErrNotFound.
func (s *Store) GetJob(ctx context.Context, id string) (Job, error) {
	j, err := scanJob(s.db.QueryRowContext(ctx, "SELECT "+jobColumns+" FROM job WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, fmt.Errorf("job %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Job{}, fmt.Errorf("read job %s: %w", id, err)
	}
	return j, nil
}

// ListJobs returns up to limit jobs, newest first. An empty status list selects all jobs.
func (s *Store) ListJobs(ctx context.Context, statuses []domain.JobStatus, limit int) ([]Job, error) {
	q := "SELECT " + jobColumns + " FROM job"
	var args []any
	if len(statuses) > 0 {
		marks := make([]string, len(statuses))
		for i, st := range statuses {
			marks[i] = "?"
			args = append(args, string(st))
		}
		q += " WHERE status IN (" + strings.Join(marks, ", ") + ")"
	}
	q += " ORDER BY created_at DESC, id LIMIT ?"
	rows, err := s.db.QueryContext(ctx, q, append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, fmt.Errorf("list jobs: %w", err)
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// FailInterruptedJobs marks as failed the jobs that were queued or running
// when the process stopped (section 5.10, rule 7).
func (s *Store) FailInterruptedJobs(ctx context.Context) error {
	result, err := jsonText(jobResult{Error: &JobError{
		Title:  "Interrupted",
		Detail: "ccd stopped before the job was done. The job wrote nothing.",
		Fix:    "Start the task again.",
	}})
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE job SET status = 'failed', finished_at = ?, result = CAST(? AS JSON)
		WHERE status IN ('queued', 'running')`, time.Now().UTC(), result)
	if err != nil {
		return fmt.Errorf("mark interrupted jobs as failed: %w", err)
	}
	return nil
}
