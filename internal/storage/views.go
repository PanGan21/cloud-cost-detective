package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// SavedView is a named Explore query.
type SavedView struct {
	ID        string
	Name      string
	Query     json.RawMessage
	CreatedAt time.Time
}

// ListViews returns the saved views, sorted by name.
func (s *Store) ListViews(ctx context.Context) ([]SavedView, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, name, CAST(query AS VARCHAR), created_at FROM saved_view ORDER BY lower(name), id")
	if err != nil {
		return nil, fmt.Errorf("list saved views: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []SavedView{}
	for rows.Next() {
		var v SavedView
		var query string
		if err := rows.Scan(&v.ID, &v.Name, &query, &v.CreatedAt); err != nil {
			return nil, fmt.Errorf("list saved views: %w", err)
		}
		v.Query = json.RawMessage(query)
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetView returns one saved view, or ErrNotFound.
func (s *Store) GetView(ctx context.Context, id string) (SavedView, error) {
	var v SavedView
	var query string
	err := s.db.QueryRowContext(ctx, "SELECT id, name, CAST(query AS VARCHAR), created_at FROM saved_view WHERE id = ?", id).
		Scan(&v.ID, &v.Name, &query, &v.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return SavedView{}, fmt.Errorf("saved view %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return SavedView{}, fmt.Errorf("read saved view %s: %w", id, err)
	}
	v.Query = json.RawMessage(query)
	return v, nil
}

// CreateView saves a new view. The name must be unique.
func (s *Store) CreateView(ctx context.Context, name string, query json.RawMessage) (SavedView, error) {
	v := SavedView{ID: NewID(), Name: name, Query: query, CreatedAt: time.Now().UTC()}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if err := checkViewName(ctx, tx, name, ""); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO saved_view VALUES (?, ?, CAST(? AS JSON), ?)", v.ID, v.Name, string(v.Query), v.CreatedAt)
		if err != nil {
			return fmt.Errorf("save view: %w", err)
		}
		return nil
	})
	if err != nil {
		return SavedView{}, err
	}
	return v, nil
}

// UpdateView replaces the name and the query of a saved view.
func (s *Store) UpdateView(ctx context.Context, id, name string, query json.RawMessage) (SavedView, error) {
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if err := checkViewName(ctx, tx, name, id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, "UPDATE saved_view SET name = ?, query = CAST(? AS JSON) WHERE id = ?", name, string(query), id)
		if err != nil {
			return fmt.Errorf("change saved view %s: %w", id, err)
		}
		return requireOne(res, "saved view", id)
	})
	if err != nil {
		return SavedView{}, err
	}
	return s.GetView(ctx, id)
}

// DeleteView deletes a saved view.
func (s *Store) DeleteView(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM saved_view WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("delete saved view %s: %w", id, err)
	}
	return requireOne(res, "saved view", id)
}

func checkViewName(ctx context.Context, tx *sql.Tx, name, exceptID string) error {
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM saved_view WHERE lower(name) = lower(?) AND id <> ?", name, exceptID).Scan(&n); err != nil {
		return fmt.Errorf("check view name: %w", err)
	}
	if n > 0 {
		return domain.Errorf(domain.KindConflict, "Choose a different name.", "A saved view with the name %q already exists.", name)
	}
	return nil
}

func requireOne(res sql.Result, what, id string) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s %s: %w", what, id, err)
	}
	if n == 0 {
		return fmt.Errorf("%s %s: %w", what, id, ErrNotFound)
	}
	return nil
}
