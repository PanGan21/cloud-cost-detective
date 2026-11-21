package plugins

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Host scans the plugin folder and keeps the trust state of the plugins in each workspace.
type Host struct {
	dir    string
	checks map[Type]Check
	// mu makes the scans and the writes of the trust state take turns, so that a scan never writes a state over
	// the state of an enable, a disable, or a removal.
	mu sync.Mutex
	// last is the result of the last scan, for the reads of the rules. mu guards it.
	last lastList
}

// lastList is the result of a scan of the workspace store, and the stamp of the folder before the scan.
type lastList struct {
	store    *storage.Store
	stamp    string
	statuses []Status
}

// New returns the host of the plugin folder <configDir>/plugins. checks validate the rule key of each rule type.
func New(configDir string, checks map[Type]Check) *Host {
	return &Host{dir: filepath.Join(configDir, storage.PluginFolder), checks: checks}
}

// Dir returns the plugin folder.
func (h *Host) Dir() string { return h.dir }

// Scan reads and validates each plugin of the folder. It needs no workspace, so the profile names of the user
// profiles are not checked.
func (h *Host) Scan() (Folder, error) { return scan(h.dir, h.checks) }

// List scans the folder and gives each plugin its state in the workspace of st (section 5.11.2). It also makes
// the workspace agree with the folder: it deletes the rows of removed plugins, writes the profiles of the
// mapping plugins, and turns off each enabled plugin whose files changed.
func (h *Host) List(ctx context.Context, st *storage.Store) (Folder, []Status, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.listLocked(ctx, st)
}

// listLocked is List for a caller that holds h.mu.
func (h *Host) listLocked(ctx context.Context, st *storage.Store) (Folder, []Status, error) {
	h.last = lastList{}
	// The stamp comes before the scan, so a change during the scan gives a new stamp at the next read.
	stamp, stampErr := folderStamp(h.dir)
	folder, err := h.Scan()
	if err != nil {
		return Folder{}, nil, err
	}
	taken, err := st.UserProfileNames(ctx)
	if err != nil {
		return Folder{}, nil, err
	}
	if err := checkProfileNames(folder.Plugins, taken); err != nil {
		return Folder{}, nil, err
	}
	if err := syncWorkspace(ctx, st, folder.Plugins); err != nil {
		return Folder{}, nil, err
	}
	rows, err := st.PluginStates(ctx)
	if err != nil {
		return Folder{}, nil, err
	}
	out := make([]Status, 0, len(folder.Plugins))
	for _, p := range folder.Plugins {
		s, err := status(ctx, st, p, rows)
		if err != nil {
			return Folder{}, nil, err
		}
		out = append(out, s)
	}
	if stampErr == nil {
		h.last = lastList{store: st, stamp: stamp, statuses: out}
	}
	return folder, out, nil
}

// RulesToRead is Rules for a read of the rule descriptions, for example the list of rules. It scans the folder
// only when the size, the time, or the name of a file changed after the last scan, so a read does not calculate
// the hash of each file. An analysis run uses Rules, which always scans.
func (h *Host) RulesToRead(ctx context.Context, st *storage.Store) ([]Status, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	all := h.last.statuses
	stamp, err := folderStamp(h.dir)
	if err != nil || h.last.store != st || h.last.stamp != stamp {
		if _, all, err = h.listLocked(ctx, st); err != nil {
			return nil, err
		}
	}
	out := []Status{}
	for _, s := range all {
		if s.State != StateInvalid && s.Manifest.Type.IsRule() {
			out = append(out, s)
		}
	}
	return out, nil
}

// folderStamp returns the path, the type, the size, and the change time of each item of the plugin folder. A
// missing folder has an empty stamp.
func folderStamp(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, e := range entries {
		err := filepath.WalkDir(filepath.Join(dir, e.Name()), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			fmt.Fprintf(&b, "%q %v %d %d\n", path, info.Mode(), info.Size(), info.ModTime().UnixNano())
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	return b.String(), nil
}

func syncWorkspace(ctx context.Context, st *storage.Store, plugins []Plugin) error {
	installed := make([]string, 0, len(plugins))
	profiles := []storage.PluginProfile{}
	for _, p := range plugins {
		installed = append(installed, p.Name)
		if p.Valid() && p.Manifest.Type == TypeMapping {
			profiles = append(profiles, storage.PluginProfile{Plugin: p.Name, ID: p.ID(), Profile: p.Profile})
		}
	}
	return st.SyncPlugins(ctx, installed, profiles)
}

// status gives a scanned plugin its state. It writes the state changed for an enabled plugin whose hash is not
// the pinned hash.
func status(ctx context.Context, st *storage.Store, p Plugin, rows map[string]storage.PluginState) (Status, error) {
	row, ok := rows[p.Name]
	s := Status{Plugin: p, State: StateOff}
	if ok {
		s.EnabledAt = row.EnabledAt
	}
	switch {
	case !p.Valid():
		s.State, s.Reason = StateInvalid, p.Problems[0].Text
	case p.Manifest.Type == TypeMapping:
		s.State = StateOn
	case !ok:
	case row.Enabled && row.SHA256 == p.Hash:
		s.State = StateOn
	case row.Enabled:
		row.Enabled, row.DisabledReason = false, storage.DisabledChanged
		if err := st.SetPluginState(ctx, row); err != nil {
			return Status{}, err
		}
		s.State, s.Reason = StateChanged, ReasonChanged
	case row.DisabledReason == storage.DisabledChanged:
		s.State, s.Reason = StateChanged, ReasonChanged
	}
	return s, nil
}

// Get returns one plugin with its state. An unknown name gives a domain error of the type plugin-not-found.
func (h *Host) Get(ctx context.Context, st *storage.Store, name string) (Status, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.getLocked(ctx, st, name)
}

// getLocked is Get for a caller that holds h.mu.
func (h *Host) getLocked(ctx context.Context, st *storage.Store, name string) (Status, error) {
	_, all, err := h.listLocked(ctx, st)
	if err != nil {
		return Status{}, err
	}
	for _, s := range all {
		if s.Name == name {
			return s, nil
		}
	}
	return Status{}, errNotFound()
}

// Rules returns each valid yaml_rule and wasm_rule plugin with its state, sorted by name. The analysis run
// gives each rule that is not on the status turned_off with RuleReason.
func (h *Host) Rules(ctx context.Context, st *storage.Store) ([]Status, error) {
	return h.valid(ctx, st, func(t Type) bool { return t.IsRule() })
}

// Programs returns each valid connector_program plugin with its state, sorted by name.
func (h *Host) Programs(ctx context.Context, st *storage.Store) ([]Status, error) {
	return h.valid(ctx, st, func(t Type) bool { return t == TypeProgram })
}

func (h *Host) valid(ctx context.Context, st *storage.Store, keep func(Type) bool) ([]Status, error) {
	_, all, err := h.List(ctx, st)
	if err != nil {
		return nil, err
	}
	out := []Status{}
	for _, s := range all {
		if s.State != StateInvalid && keep(s.Manifest.Type) {
			out = append(out, s)
		}
	}
	return out, nil
}

// RuleReason returns the reason of the run status turned_off of a rule plugin that is not on (section 5.11.4).
func RuleReason(s Status) string {
	if s.State == StateChanged {
		return RuleReasonChanged
	}
	return RuleReasonOff
}

// ErrChanged is the error of a load of a plugin whose files changed after the enable (section 5.11.2).
var ErrChanged = &domain.Error{Kind: domain.KindConflict, Type: "plugin-changed",
	Detail: "The plugin files changed.", Fix: "Enable the plugin again in Settings > Plugins."}

// Load scans one plugin before a start of its code, for example a test or a fetch of a program. The plugin
// must be on. A plugin whose files changed gives ErrChanged, and the host turns it off. A plugin that is off
// gives the text of NeedsPlugin.
func (h *Host) Load(ctx context.Context, st *storage.Store, name string) (Status, error) {
	s, err := h.Get(ctx, st, name)
	if err != nil {
		return Status{}, err
	}
	switch s.State {
	case StateOn:
		return s, nil
	case StateChanged:
		return Status{}, ErrChanged
	case StateInvalid:
		return Status{}, errInvalid(s)
	}
	return Status{}, domain.Errorf(domain.KindConflict, "Enable it in Settings > Plugins.", "%s", NeedsPlugin(name))
}

// NeedsPlugin returns the reason of a connection whose program is not on (section 5.11.1), for example
// "Needs the plugin cmdb.". The fix is "Enable it in Settings > Plugins.".
func NeedsPlugin(name string) string { return "Needs the plugin " + name + "." }

// Enable pins the hash sha256 and turns the plugin on (section 5.11.2). A hash that is not the current hash
// gives a domain error of the type plugin-changed. The caller starts a program and calls Info after the
// enable. If Info fails, the caller calls Disable.
func (h *Host) Enable(ctx context.Context, st *storage.Store, name, sha256 string) (Status, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	defer func() { h.last = lastList{} }()
	s, err := h.changeable(ctx, st, name)
	if err != nil {
		return Status{}, err
	}
	if sha256 != s.Hash {
		e := domain.Errorf(domain.KindConflict, "Read the new details, then enable the plugin again.", "The plugin files changed after you opened this dialog.")
		e.Type = "plugin-changed"
		return Status{}, e
	}
	now := time.Now().UTC()
	row := storage.PluginState{Name: name, Type: string(s.Manifest.Type), Version: s.Manifest.Version, SHA256: s.Hash, Enabled: true, EnabledAt: &now}
	if err := st.SetPluginState(ctx, row); err != nil {
		return Status{}, err
	}
	s.State, s.Reason, s.EnabledAt = StateOn, "", &now
	return s, nil
}

// Disable turns the plugin off and clears the reason changed.
func (h *Host) Disable(ctx context.Context, st *storage.Store, name string) (Status, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	defer func() { h.last = lastList{} }()
	s, err := h.changeable(ctx, st, name)
	if err != nil {
		return Status{}, err
	}
	rows, err := st.PluginStates(ctx)
	if err != nil {
		return Status{}, err
	}
	row, ok := rows[name]
	if !ok {
		row = storage.PluginState{Name: name, SHA256: s.Hash}
	}
	row.Type, row.Version, row.Enabled, row.DisabledReason = string(s.Manifest.Type), s.Manifest.Version, false, ""
	if err := st.SetPluginState(ctx, row); err != nil {
		return Status{}, err
	}
	s.State, s.Reason = StateOff, ""
	return s, nil
}

// changeable returns a plugin that an enable or a disable can change. The caller holds h.mu.
func (h *Host) changeable(ctx context.Context, st *storage.Store, name string) (Status, error) {
	s, err := h.getLocked(ctx, st, name)
	if err != nil {
		return Status{}, err
	}
	if s.State == StateInvalid {
		return Status{}, errInvalid(s)
	}
	if s.Manifest.Type == TypeMapping {
		e := domain.Errorf(domain.KindInvalid, "Imports can use the profile with no enable.", "A mapping profile needs no enable.")
		e.Type = "plugin-no-enable"
		return Status{}, e
	}
	return s, nil
}

// Removed is the result of a removal.
type Removed struct {
	// Status is the plugin before the removal.
	Status Status
	// DeletedConnections is the number of connections of a program that the removal marked as deleted.
	DeletedConnections int
}

// Remove deletes the plugin folder and the data of the plugin in the workspace of st (section 5.11.1). The
// findings and the rule settings of a rule stay. The connections of a program are marked as deleted.
func (h *Host) Remove(ctx context.Context, st *storage.Store, name string) (Removed, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	defer func() { h.last = lastList{} }()
	s, err := h.getLocked(ctx, st, name)
	if err != nil {
		return Removed{}, err
	}
	if err := removeFolder(h.dir, name); err != nil {
		return Removed{}, err
	}
	n, err := st.RemovePlugin(ctx, name, ID(name), time.Now())
	if err != nil {
		return Removed{}, err
	}
	return Removed{Status: s, DeletedConnections: n}, nil
}

// removeFolder renames the plugin folder to a temporary name first, so that a scan never sees a part of it.
func removeFolder(dir, name string) error {
	tmp, err := os.MkdirTemp(dir, ".remove-")
	if err != nil {
		return fmt.Errorf("remove plugin %s: %w", name, err)
	}
	target := filepath.Join(tmp, name)
	if err := os.Rename(filepath.Join(dir, name), target); err != nil {
		return errors.Join(fmt.Errorf("remove plugin %s: %w", name, err), os.Remove(tmp))
	}
	if err := os.RemoveAll(tmp); err != nil {
		return fmt.Errorf("remove plugin %s: %w", name, err)
	}
	return nil
}

func errNotFound() error {
	e := domain.Errorf(domain.KindNotFound, "Check the name in the list of plugins.", "No plugin has this name.")
	e.Type = "plugin-not-found"
	return e
}

func errInvalid(s Status) error {
	e := domain.Errorf(domain.KindInvalid, s.Problems[0].Fix, "%s", s.Problems[0].Text)
	e.Type = "plugin-invalid"
	return e
}
