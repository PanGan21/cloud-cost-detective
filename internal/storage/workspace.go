package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// File names in a workspace folder.
const (
	DatabaseFile = "ccd.duckdb"
	ServerFile   = "server.json"
	LockFile     = ".lock"
	currentFile  = "current"
)

// PluginFolder is the folder of the plugins in the root (section 5.11.1). It is a reserved workspace name.
const PluginFolder = "plugins"

// DefaultWorkspace is the name of the workspace that ccd uses when the user selected no other workspace.
const DefaultWorkspace = "default"

// ErrLocked is the error when another process holds the workspace lock.
var ErrLocked = errors.New("another ccd process uses this workspace")

// Lock is the held lock file of a workspace.
type Lock struct {
	f *os.File
}

// AcquireLock makes the workspace folder if needed and takes its lock file
// without waiting. It returns ErrLocked if another process holds the lock.
func AcquireLock(dir string) (*Lock, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("make workspace folder %s: %w", dir, err)
	}
	f, err := os.OpenFile(filepath.Join(dir, LockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open workspace lock: %w", err)
	}
	if err := lockFile(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &Lock{f: f}, nil
}

// Release releases the lock.
func (l *Lock) Release() error {
	return errors.Join(unlockFile(l.f), l.f.Close())
}

// ServerInfo is the content of server.json: how the CLI reaches the running server.
type ServerInfo struct {
	PID   int    `json:"pid"`
	Host  string `json:"host"`
	Port  int    `json:"port"`
	Token string `json:"token"`
}

// WriteServerInfo writes server.json with the permission 0600, because it holds the access token.
func WriteServerInfo(dir string, info ServerInfo) error {
	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return fmt.Errorf("write %s: %w", ServerFile, err)
	}
	return WritePrivateFile(filepath.Join(dir, ServerFile), data)
}

// WritePrivateFile writes a file that only the user can read, with the
// permission 0600. It writes a new file and puts it in place in one step.
func WritePrivateFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// ReadServerInfo reads server.json. It returns an error that wraps
// os.ErrNotExist when no server has written the file.
func ReadServerInfo(dir string) (ServerInfo, error) {
	data, err := os.ReadFile(filepath.Join(dir, ServerFile))
	if err != nil {
		return ServerInfo{}, err
	}
	var info ServerInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return ServerInfo{}, fmt.Errorf("read %s: %w", ServerFile, err)
	}
	return info, nil
}

// RemoveServerInfo deletes server.json.
func RemoveServerInfo(dir string) error {
	err := os.Remove(filepath.Join(dir, ServerFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete %s: %w", ServerFile, err)
	}
	return nil
}

// DefaultRoot returns the folder that holds the workspaces: ~/.cloud-cost-detective.
func DefaultRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find the home folder: %w", err)
	}
	return filepath.Join(home, ".cloud-cost-detective"), nil
}

var workspaceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidateWorkspaceName reports why name cannot be a workspace name.
func ValidateWorkspaceName(name string) error {
	if !workspaceName.MatchString(name) {
		return fmt.Errorf("%q is not a workspace name: use up to 64 letters, digits, dots, dashes, or underscores", name)
	}
	// Some file systems ignore case, so Plugins is the plugin folder too.
	if strings.EqualFold(name, PluginFolder) {
		return errors.New("plugins is a reserved name. Use another name.")
	}
	return nil
}

// CurrentWorkspace returns the name of the workspace that "ccd workspace use" selected.
func CurrentWorkspace(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, currentFile))
	if errors.Is(err, os.ErrNotExist) {
		return DefaultWorkspace, nil
	}
	if err != nil {
		return "", fmt.Errorf("read the current workspace: %w", err)
	}
	name := strings.TrimSpace(string(data))
	if err := ValidateWorkspaceName(name); err != nil {
		return "", fmt.Errorf("file %s: %w", filepath.Join(root, currentFile), err)
	}
	return name, nil
}

// UseWorkspace makes name the current workspace.
func UseWorkspace(root, name string) error {
	if err := ValidateWorkspaceName(name); err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return fmt.Errorf("make folder %s: %w", root, err)
	}
	if err := os.WriteFile(filepath.Join(root, currentFile), []byte(name+"\n"), 0o600); err != nil {
		return fmt.Errorf("select workspace %s: %w", name, err)
	}
	return nil
}

// ListWorkspaces returns the names of the workspaces in root, sorted.
func ListWorkspaces(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list workspaces in %s: %w", root, err)
	}
	names := []string{}
	for _, e := range entries {
		if e.IsDir() && ValidateWorkspaceName(e.Name()) == nil {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names, nil
}

// CreateWorkspace makes the folder of a new workspace.
func CreateWorkspace(root, name string) (string, error) {
	if err := ValidateWorkspaceName(name); err != nil {
		return "", err
	}
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", fmt.Errorf("make folder %s: %w", root, err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("workspace %s already exists", name)
		}
		return "", fmt.Errorf("make workspace %s: %w", name, err)
	}
	return dir, nil
}

// DeleteWorkspace deletes a workspace folder with its database and archive.
// It returns ErrLocked if a process uses the workspace. Before it removes the
// folder, it gives forget the IDs of all connections, also of the deleted ones,
// so that the caller can delete their secrets (section 5.9.2). A database that
// it cannot read gives forget no IDs and the read error, and the deletion
// continues. An error of forget stops the deletion.
func DeleteWorkspace(root, name string, forget func(connectionIDs []string, readErr error) error) error {
	if err := ValidateWorkspaceName(name); err != nil {
		return err
	}
	dir := filepath.Join(root, name)
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("workspace %s does not exist", name)
	}
	if err := removeLocked(dir, forget); err != nil {
		return fmt.Errorf("delete workspace %s: %w", name, err)
	}
	current, err := CurrentWorkspace(root)
	if err == nil && current == name {
		if err := os.Remove(filepath.Join(root, currentFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("reset the current workspace: %w", err)
		}
	}
	return nil
}

// connectionIDs reads the IDs of all connections of the database in dir. A
// workspace with no database or with an older schema has none.
func connectionIDs(dir string) ([]string, error) {
	path := filepath.Join(dir, DatabaseFile)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	ctx := context.Background()
	db, err := Open(ctx, path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	var tables int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM duckdb_tables() WHERE table_name = 'connection'").Scan(&tables); err != nil {
		return nil, fmt.Errorf("read the connections: %w", err)
	}
	if tables == 0 {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, "SELECT id FROM connection ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("read the connections: %w", err)
	}
	return scanStrings(rows)
}

// removeLocked deletes the content of dir while it holds the lock, so that no
// process opens the workspace during the deletion. Then it deletes dir.
func removeLocked(dir string, forget func(connectionIDs []string, readErr error) error) error {
	lock, err := AcquireLock(dir)
	if err != nil {
		return err
	}
	if err := forget(connectionIDs(dir)); err != nil {
		return errors.Join(err, lock.Release())
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return errors.Join(err, lock.Release())
	}
	for _, e := range entries {
		if e.Name() == LockFile {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return errors.Join(err, lock.Release())
		}
	}
	if err := lock.Release(); err != nil {
		return err
	}
	return os.RemoveAll(dir)
}
