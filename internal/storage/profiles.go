package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// MappingProfile is a stored mapping profile. Definition is its YAML text. Plugin is the name of the mapping
// plugin of the profile, empty for a built-in or user profile.
type MappingProfile struct {
	ID         string
	Name       string
	Version    int
	BuiltIn    bool
	Definition string
	Plugin     string
	Mapping    domain.Mapping
}

const profileColumns = "id, name, version, built_in, definition, COALESCE(plugin, '')"

func scanProfile(r rowScanner) (MappingProfile, error) {
	var p MappingProfile
	if err := r.Scan(&p.ID, &p.Name, &p.Version, &p.BuiltIn, &p.Definition, &p.Plugin); err != nil {
		return MappingProfile{}, err
	}
	parsed, err := mappings.Parse([]byte(p.Definition))
	if err != nil {
		return MappingProfile{}, fmt.Errorf("mapping profile %s: %w", p.ID, err)
	}
	p.Mapping = parsed.Mapping
	return p, nil
}

// syncBuiltInProfiles writes the built-in profiles of this executable.
func (s *Store) syncBuiltInProfiles(ctx context.Context) error {
	builtIns, err := mappings.BuiltIns()
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM mapping_profile WHERE built_in"); err != nil {
			return fmt.Errorf("write built-in mapping profiles: %w", err)
		}
		for _, b := range builtIns {
			if _, err := tx.ExecContext(ctx, "INSERT INTO mapping_profile (id, name, version, built_in, definition) VALUES (?, ?, 1, TRUE, ?)", b.ID, b.Profile.Name, b.Definition); err != nil {
				return fmt.Errorf("write built-in mapping profile %s: %w", b.ID, err)
			}
		}
		return nil
	})
}

// ListProfiles returns the built-in profiles first, then the saved ones by name.
func (s *Store) ListProfiles(ctx context.Context) ([]MappingProfile, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+profileColumns+" FROM mapping_profile ORDER BY built_in DESC, lower(name), id")
	if err != nil {
		return nil, fmt.Errorf("list mapping profiles: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []MappingProfile{}
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, fmt.Errorf("list mapping profiles: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetProfile returns one profile, or ErrNotFound.
func (s *Store) GetProfile(ctx context.Context, id string) (MappingProfile, error) {
	p, err := scanProfile(s.db.QueryRowContext(ctx, "SELECT "+profileColumns+" FROM mapping_profile WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return MappingProfile{}, fmt.Errorf("mapping profile %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return MappingProfile{}, fmt.Errorf("read mapping profile %s: %w", id, err)
	}
	return p, nil
}

// CreateProfile saves a new profile. The name must be unique.
func (s *Store) CreateProfile(ctx context.Context, p mappings.Profile) (MappingProfile, error) {
	def, err := mappings.Format(p)
	if err != nil {
		return MappingProfile{}, err
	}
	id := NewID()
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if err := checkProfileName(ctx, tx, p.Name, ""); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO mapping_profile (id, name, version, built_in, definition) VALUES (?, ?, 1, FALSE, ?)", id, p.Name, string(def)); err != nil {
			return fmt.Errorf("save mapping profile: %w", err)
		}
		return nil
	})
	if err != nil {
		return MappingProfile{}, err
	}
	return s.GetProfile(ctx, id)
}

// UpdateProfile replaces the name and the mapping of a saved profile and
// increases its version. Built-in profiles cannot change.
func (s *Store) UpdateProfile(ctx context.Context, id string, p mappings.Profile) (MappingProfile, error) {
	def, err := mappings.Format(p)
	if err != nil {
		return MappingProfile{}, err
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if err := requireUserProfile(ctx, tx, id); err != nil {
			return err
		}
		if err := checkProfileName(ctx, tx, p.Name, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE mapping_profile SET name = ?, definition = ?, version = version + 1 WHERE id = ?", p.Name, string(def), id)
		if err != nil {
			return fmt.Errorf("change mapping profile %s: %w", id, err)
		}
		return nil
	})
	if err != nil {
		return MappingProfile{}, err
	}
	return s.GetProfile(ctx, id)
}

// DeleteProfile deletes a saved profile. Imports keep their own copy of the mapping.
func (s *Store) DeleteProfile(ctx context.Context, id string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := requireUserProfile(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM mapping_profile WHERE id = ?", id); err != nil {
			return fmt.Errorf("delete mapping profile %s: %w", id, err)
		}
		return nil
	})
}

func requireUserProfile(ctx context.Context, tx *sql.Tx, id string) error {
	var builtIn, fromPlugin bool
	err := tx.QueryRowContext(ctx, "SELECT built_in, plugin IS NOT NULL FROM mapping_profile WHERE id = ?", id).Scan(&builtIn, &fromPlugin)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("mapping profile %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("read mapping profile %s: %w", id, err)
	}
	if fromPlugin {
		e := domain.Errorf(domain.KindConflict, "Change the plugin file, then install it again.", "This mapping profile is from a plugin and cannot change.")
		e.Type = "profile-from-plugin"
		return e
	}
	if builtIn {
		return domain.Errorf(domain.KindConflict, "Save a copy with a new name and change the copy.",
			"Mapping profile %s is built in and cannot change.", id)
	}
	return nil
}

func checkProfileName(ctx context.Context, tx *sql.Tx, name, exceptID string) error {
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM mapping_profile WHERE lower(name) = lower(?) AND id <> ?", name, exceptID).Scan(&n); err != nil {
		return fmt.Errorf("check mapping profile name: %w", err)
	}
	if n > 0 {
		return domain.Errorf(domain.KindConflict, "Choose a different name.", "A mapping profile with the name %q already exists.", name)
	}
	return nil
}
