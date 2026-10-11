package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// Settings returns all stored settings as raw JSON values by key.
func (s *Store) Settings(ctx context.Context) (map[string]json.RawMessage, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT key, CAST(value AS VARCHAR) FROM setting")
	if err != nil {
		return nil, fmt.Errorf("read settings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]json.RawMessage{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, fmt.Errorf("read settings: %w", err)
		}
		out[key] = json.RawMessage(value)
	}
	return out, rows.Err()
}

// PutSettings stores the values in one transaction.
func (s *Store) PutSettings(ctx context.Context, values map[string]any) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		for k, v := range values {
			if err := putSetting(ctx, tx, k, v); err != nil {
				return err
			}
		}
		return nil
	})
}

func putSetting(ctx context.Context, tx *sql.Tx, key string, value any) error {
	text, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("save setting %s: %w", key, err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM setting WHERE key = ?", key); err != nil {
		return fmt.Errorf("save setting %s: %w", key, err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO setting VALUES (?, CAST(? AS JSON), ?)", key, string(text), time.Now().UTC()); err != nil {
		return fmt.Errorf("save setting %s: %w", key, err)
	}
	return nil
}
