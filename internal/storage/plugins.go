package storage

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// DisabledChanged is the disabled_reason of a plugin whose files changed after the enable (section 5.11.2).
const DisabledChanged = "changed"

// PluginState is one row of plugin_state (section 6).
type PluginState struct {
	Name           string
	Type           string
	Version        string
	SHA256         string
	Enabled        bool
	EnabledAt      *time.Time
	DisabledReason string
	UpdatedAt      time.Time
}

// PluginStates returns the rows of plugin_state by plugin name.
func (s *Store) PluginStates(ctx context.Context) (map[string]PluginState, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, type, version, sha256, enabled, enabled_at, COALESCE(disabled_reason, ''), updated_at
		FROM plugin_state`)
	if err != nil {
		return nil, fmt.Errorf("read the plugin states: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]PluginState{}
	for rows.Next() {
		var p PluginState
		var enabledAt sql.NullTime
		if err := rows.Scan(&p.Name, &p.Type, &p.Version, &p.SHA256, &p.Enabled, &enabledAt, &p.DisabledReason, &p.UpdatedAt); err != nil {
			return nil, fmt.Errorf("read the plugin states: %w", err)
		}
		p.EnabledAt = timePtr(enabledAt)
		out[p.Name] = p
	}
	return out, rows.Err()
}

// SetPluginState writes the row of the plugin p.Name. UpdatedAt is the time of the write.
func (s *Store) SetPluginState(ctx context.Context, p PluginState) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM plugin_state WHERE name = ?", p.Name); err != nil {
			return fmt.Errorf("save the state of plugin %s: %w", p.Name, err)
		}
		var enabledAt any
		if p.EnabledAt != nil {
			enabledAt = p.EnabledAt.UTC()
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO plugin_state VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			p.Name, p.Type, p.Version, p.SHA256, p.Enabled, enabledAt, nullString(p.DisabledReason), time.Now().UTC())
		if err != nil {
			return fmt.Errorf("save the state of plugin %s: %w", p.Name, err)
		}
		return nil
	})
}

// PluginProfile is the mapping profile of a valid mapping plugin.
type PluginProfile struct {
	Plugin  string
	ID      string
	Profile mappings.Profile
}

// SyncPlugins makes the workspace agree with the plugin folder (section 5.11.1 and 5.11.3). It deletes the
// plugin_state rows of each plugin that is not in installed. It replaces the plugin profiles with profiles.
func (s *Store) SyncPlugins(ctx context.Context, installed []string, profiles []PluginProfile) error {
	defs := make([]string, len(profiles))
	for i, p := range profiles {
		def, err := mappings.Format(p.Profile)
		if err != nil {
			return err
		}
		defs[i] = string(def)
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		query, args := "DELETE FROM plugin_state", []any{}
		if len(installed) > 0 {
			query += " WHERE name NOT IN (" + marks(len(installed)) + ")"
			for _, n := range installed {
				args = append(args, n)
			}
		}
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("delete the states of removed plugins: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM mapping_profile WHERE plugin IS NOT NULL"); err != nil {
			return fmt.Errorf("write the mapping profiles of plugins: %w", err)
		}
		for i, p := range profiles {
			_, err := tx.ExecContext(ctx, `INSERT INTO mapping_profile (id, name, version, built_in, definition, plugin)
				VALUES (?, ?, 1, FALSE, ?, ?)`, p.ID, p.Profile.Name, defs[i], p.Plugin)
			if err != nil {
				return fmt.Errorf("write the mapping profile of plugin %s: %w", p.Plugin, err)
			}
		}
		return nil
	})
}

// UserProfileNames returns the names of the profiles that the user saved.
func (s *Store) UserProfileNames(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT name FROM mapping_profile WHERE NOT built_in AND plugin IS NULL ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("read the mapping profile names: %w", err)
	}
	return scanStrings(rows)
}

// RemovePlugin deletes the workspace data of a removed plugin (section 5.11.1): its plugin_state row and its
// mapping profile. It marks the connections of the connector ID connector as deleted at the time at. It returns
// the number of these connections. Their imports stay.
func (s *Store) RemovePlugin(ctx context.Context, name, connector string, at time.Time) (int, error) {
	var deleted int64
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM plugin_state WHERE name = ?", name); err != nil {
			return fmt.Errorf("delete the state of plugin %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM mapping_profile WHERE plugin = ?", name); err != nil {
			return fmt.Errorf("delete the mapping profile of plugin %s: %w", name, err)
		}
		res, err := tx.ExecContext(ctx, "UPDATE connection SET deleted_at = ? WHERE connector = ? AND deleted_at IS NULL", at.UTC(), connector)
		if err != nil {
			return fmt.Errorf("delete the connections of plugin %s: %w", name, err)
		}
		deleted, err = res.RowsAffected()
		return err
	})
	return int(deleted), err
}

func marks(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}
