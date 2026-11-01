package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Conversation is one row of the ai_conversation table.
type Conversation struct {
	ID        string
	CreatedAt time.Time
	Endpoint  string
	Model     string
	Mode      string
	// Privacy is the JSON text of the sharing switches and the tag allowlist of the conversation.
	Privacy string
	EndedAt *time.Time
	// QuestionCount is the number of answered questions of the conversation. A question with no answer does not
	// count, so that "Try again" does not use one of the questions. The reads set it.
	QuestionCount int
}

const conversationColumns = `c.id, c.created_at, c.endpoint, c.model, c.mode, c.privacy, c.ended_at,
	(SELECT count(*) FROM ai_log l WHERE l.conversation_id = c.id AND l.deleted_at IS NULL AND l.status = 'answered')`

func scanConversation(r rowScanner) (Conversation, error) {
	var c Conversation
	var ended sql.NullTime
	var count int64
	if err := r.Scan(&c.ID, &c.CreatedAt, &c.Endpoint, &c.Model, &c.Mode, &c.Privacy, &ended, &count); err != nil {
		return Conversation{}, err
	}
	if ended.Valid {
		c.EndedAt = &ended.Time
	}
	c.QuestionCount = int(count)
	return c, nil
}

// CreateConversation stores a new conversation.
func (s *Store) CreateConversation(ctx context.Context, c Conversation) error {
	_, err := s.db.ExecContext(ctx, "INSERT INTO ai_conversation VALUES (?, ?, ?, ?, ?, ?, ?, NULL)",
		c.ID, c.CreatedAt, c.Endpoint, c.Model, c.Mode, c.Privacy, timeValue(c.EndedAt))
	if err != nil {
		return fmt.Errorf("save conversation: %w", err)
	}
	return nil
}

// GetConversation returns one conversation, or ErrNotFound.
func (s *Store) GetConversation(ctx context.Context, id string) (Conversation, error) {
	c, err := scanConversation(s.db.QueryRowContext(ctx, "SELECT "+conversationColumns+" FROM ai_conversation c WHERE c.id = ? AND c.deleted_at IS NULL", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Conversation{}, fmt.Errorf("conversation %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Conversation{}, fmt.Errorf("read conversation %s: %w", id, err)
	}
	return c, nil
}

// Conversations returns all conversations, newest first.
func (s *Store) Conversations(ctx context.Context) ([]Conversation, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+conversationColumns+" FROM ai_conversation c WHERE c.deleted_at IS NULL ORDER BY c.created_at DESC, c.id")
	if err != nil {
		return nil, fmt.Errorf("list conversations: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Conversation{}
	for rows.Next() {
		c, err := scanConversation(rows)
		if err != nil {
			return nil, fmt.Errorf("list conversations: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// EndConversations ends each open conversation with another endpoint, model, mode, or privacy settings.
func (s *Store) EndConversations(ctx context.Context, endpoint, model, mode, privacy string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE ai_conversation SET ended_at = ?
		WHERE ended_at IS NULL AND deleted_at IS NULL AND (endpoint <> ? OR model <> ? OR mode <> ? OR privacy <> ?)`, at, endpoint, model, mode, privacy)
	if err != nil {
		return fmt.Errorf("end conversations: %w", err)
	}
	return nil
}

// AILog is one row of the ai_log table. The JSON fields hold the exact
// values that the AI assistant wrote.
type AILog struct {
	ID string
	// ConversationID is empty for a report paragraph.
	ConversationID string
	Source         string
	Turn           int
	At             time.Time
	Question       string
	Requests       json.RawMessage
	Responses      json.RawMessage
	// Answer and Validation are empty when the row has none.
	Answer        json.RawMessage
	Evidence      json.RawMessage
	Status        string
	Validation    json.RawMessage
	PromptVersion string
	DurationMS    int64
	// Endpoint is the AI provider that the row sent its requests to.
	Endpoint string
}

// AddAILog stores one AI log row.
func (s *Store) AddAILog(ctx context.Context, l AILog) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO ai_log VALUES (?, ?, ?, ?, ?, ?, CAST(? AS JSON), CAST(? AS JSON),
		CAST(? AS JSON), CAST(? AS JSON), ?, CAST(? AS JSON), ?, ?, ?, NULL)`,
		l.ID, nullString(l.ConversationID), l.Source, l.Turn, l.At, l.Question, string(l.Requests), string(l.Responses),
		rawValue(l.Answer), string(l.Evidence), l.Status, rawValue(l.Validation), l.PromptVersion, l.DurationMS, l.Endpoint)
	if err != nil {
		return fmt.Errorf("save AI log row: %w", err)
	}
	return nil
}

func rawValue(b json.RawMessage) any {
	if len(b) == 0 {
		return nil
	}
	return string(b)
}

const aiLogSummaryColumns = `id, COALESCE(conversation_id, ''), source, turn, "at", question, status, prompt_version, duration_ms, endpoint`

const aiLogColumns = aiLogSummaryColumns + `, CAST(requests AS VARCHAR), CAST(responses AS VARCHAR),
	COALESCE(CAST(answer AS VARCHAR), ''), CAST(evidence AS VARCHAR), COALESCE(CAST(validation_result AS VARCHAR), '')`

func scanAILog(r rowScanner, full bool) (AILog, error) {
	var l AILog
	dest := []any{&l.ID, &l.ConversationID, &l.Source, &l.Turn, &l.At, &l.Question, &l.Status, &l.PromptVersion, &l.DurationMS, &l.Endpoint}
	var requests, responses, answer, evidence, validation string
	if full {
		dest = append(dest, &requests, &responses, &answer, &evidence, &validation)
	}
	if err := r.Scan(dest...); err != nil {
		return AILog{}, err
	}
	if full {
		l.Requests, l.Responses, l.Evidence = json.RawMessage(requests), json.RawMessage(responses), json.RawMessage(evidence)
		if answer != "" {
			l.Answer = json.RawMessage(answer)
		}
		if validation != "" {
			l.Validation = json.RawMessage(validation)
		}
	}
	return l, nil
}

// GetAILog returns one AI log row with its bodies, or ErrNotFound.
func (s *Store) GetAILog(ctx context.Context, id string) (AILog, error) {
	l, err := scanAILog(s.db.QueryRowContext(ctx, "SELECT "+aiLogColumns+" FROM ai_log WHERE id = ? AND deleted_at IS NULL", id), true)
	if errors.Is(err, sql.ErrNoRows) {
		return AILog{}, fmt.Errorf("AI log row %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return AILog{}, fmt.Errorf("read AI log row %s: %w", id, err)
	}
	return l, nil
}

// ConversationLog returns the AI log rows of a conversation with their bodies, oldest first.
func (s *Store) ConversationLog(ctx context.Context, conversationID string) ([]AILog, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+aiLogColumns+" FROM ai_log WHERE conversation_id = ? AND deleted_at IS NULL ORDER BY turn, \"at\"", conversationID)
	if err != nil {
		return nil, fmt.Errorf("read conversation %s: %w", conversationID, err)
	}
	defer func() { _ = rows.Close() }()
	out := []AILog{}
	for rows.Next() {
		l, err := scanAILog(rows, true)
		if err != nil {
			return nil, fmt.Errorf("read conversation %s: %w", conversationID, err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// AILogs returns up to limit AI log rows with no bodies, newest first. It also
// returns the number of all rows and the size of their stored bodies in bytes.
func (s *Store) AILogs(ctx context.Context, limit int) ([]AILog, int, int64, error) {
	var count, size int64
	err := s.db.QueryRowContext(ctx, `SELECT count(*), COALESCE(sum(strlen(CAST(requests AS VARCHAR)) + strlen(CAST(responses AS VARCHAR))
		+ strlen(COALESCE(CAST(answer AS VARCHAR), '')) + strlen(CAST(evidence AS VARCHAR))), 0) FROM ai_log WHERE deleted_at IS NULL`).Scan(&count, &size)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("read the AI log: %w", err)
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+aiLogSummaryColumns+" FROM ai_log WHERE deleted_at IS NULL ORDER BY \"at\" DESC, id LIMIT ?", limit)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("read the AI log: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []AILog{}
	for rows.Next() {
		l, err := scanAILog(rows, false)
		if err != nil {
			return nil, 0, 0, fmt.Errorf("read the AI log: %w", err)
		}
		out = append(out, l)
	}
	return out, int(count), size, rows.Err()
}

var aiTables = []string{"ai_log", "ai_conversation"}

// purgeDeletedAI removes the deleted AI log rows and conversations permanently.
// The ai_answer jobs keep their answers in their results, so it also clears
// each answer whose log row no longer exists. The error of a job stays.
func purgeDeletedAI(ctx context.Context, tx *sql.Tx) error {
	for _, table := range aiTables {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE deleted_at IS NOT NULL"); err != nil {
			return fmt.Errorf("remove the AI log: %w", err)
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE job SET result = CASE WHEN json_extract(result, '$.error') IS NULL THEN NULL
			ELSE json_object('error', json_extract(result, '$.error')) END
		WHERE kind = 'ai_answer' AND json_extract(result, '$.result') IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM ai_log l WHERE l.id = json_extract_string(job.result, '$.result.log_id'))`)
	if err != nil {
		return fmt.Errorf("remove the answers of the AI log from the jobs: %w", err)
	}
	return nil
}

// DeleteAILog marks all AI log rows and all conversations as deleted at the
// time. The user can undo only the latest delete, so it first removes the rows
// of earlier deletes permanently. The pseudonym table stays. The jobs do not show
// the answers of deleted rows (see jobColumns).
func (s *Store) DeleteAILog(ctx context.Context, at time.Time) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := purgeDeletedAI(ctx, tx); err != nil {
			return err
		}
		for _, table := range aiTables {
			if _, err := tx.ExecContext(ctx, "UPDATE "+table+" SET deleted_at = ? WHERE deleted_at IS NULL", at); err != nil {
				return fmt.Errorf("delete the AI log: %w", err)
			}
		}
		return nil
	})
}

// RestoreAILog undoes DeleteAILog. It reports false when no deleted rows exist.
func (s *Store) RestoreAILog(ctx context.Context) (bool, error) {
	restored := false
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		for _, table := range aiTables {
			res, err := tx.ExecContext(ctx, "UPDATE "+table+" SET deleted_at = NULL WHERE deleted_at IS NOT NULL")
			if err != nil {
				return fmt.Errorf("restore the AI log: %w", err)
			}
			if n, err := res.RowsAffected(); err == nil && n > 0 {
				restored = true
			}
		}
		return nil
	})
	return restored, err
}

// PurgeAILog removes the deleted AI log rows and conversations permanently. A
// checkpoint then writes the change to the database file, so that the removed
// text does not stay in the write-ahead log.
func (s *Store) PurgeAILog(ctx context.Context) error {
	if err := s.inTx(ctx, func(tx *sql.Tx) error { return purgeDeletedAI(ctx, tx) }); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, "FORCE CHECKPOINT"); err != nil {
		return fmt.Errorf("write the database file: %w", err)
	}
	return nil
}
