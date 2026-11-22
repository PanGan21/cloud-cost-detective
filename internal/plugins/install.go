package plugins

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// ProblemsError is the error of an install of a plugin with problems.
type ProblemsError struct {
	Problems []Problem
}

func (e *ProblemsError) Error() string {
	texts := make([]string, len(e.Problems))
	for i, p := range e.Problems {
		texts[i] = p.Text
	}
	return "Cannot install the plugin: " + strings.Join(texts, " ")
}

// Install copies the plugin at path into the plugin folder (section 5.11.1). path is a plugin folder, or one
// manifest file of the type mapping or yaml_rule. A plugin with problems gives a *ProblemsError, and the
// install leaves no part of it. An installed plugin with the same name gives a domain error of the type
// plugin-exists, unless replace is true. The install runs no plugin code and changes no workspace.
func (h *Host) Install(path string, replace bool) (Plugin, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	defer func() { h.last = lastList{} }()
	info, err := os.Stat(path)
	if err != nil {
		return Plugin{}, domain.Errorf(domain.KindInvalid, "Give the path of a plugin folder or of a plugin.yaml file.", "The plugin path cannot be read.")
	}
	if err := os.MkdirAll(h.dir, 0o700); err != nil {
		return Plugin{}, fmt.Errorf("make the plugin folder %s: %w", h.dir, err)
	}
	tmp, err := os.MkdirTemp(h.dir, ".install-")
	if err != nil {
		return Plugin{}, fmt.Errorf("install the plugin: %w", err)
	}
	p, err := h.installTo(tmp, path, info, replace)
	if err != nil {
		return Plugin{}, errors.Join(err, os.RemoveAll(tmp))
	}
	return p, nil
}

func (h *Host) installTo(tmp, path string, info fs.FileInfo, replace bool) (Plugin, error) {
	source := path
	if !info.IsDir() {
		var err error
		if source, err = manifestFolder(tmp, path); err != nil {
			return Plugin{}, err
		}
	}
	name := filepath.Base(source)
	p := load(source, name, h.checks)
	if p.Valid() {
		if err := h.checkInstalledProfiles(&p, replace); err != nil {
			return Plugin{}, err
		}
	}
	if !p.Valid() {
		return Plugin{}, &ProblemsError{Problems: p.Problems}
	}
	target := filepath.Join(h.dir, name)
	if _, err := os.Lstat(target); err == nil && !replace {
		e := domain.Errorf(domain.KindConflict, "Add --replace to replace it.", "A plugin with the name %s is installed.", name)
		e.Type = "plugin-exists"
		return Plugin{}, e
	}
	copied := filepath.Join(tmp, "copy")
	if info.IsDir() {
		if err := copyFolder(source, copied); err != nil {
			return Plugin{}, err
		}
	} else if err := os.Rename(source, copied); err != nil {
		return Plugin{}, fmt.Errorf("install the plugin: %w", err)
	}
	// The copy must have the files that the validation read.
	if got := load(copied, name, nil); got.Hash != p.Hash {
		return Plugin{}, domain.Errorf(domain.KindConflict, "Run the install again.", "The plugin files changed during the install.")
	}
	if err := replaceFolder(copied, target, tmp); err != nil {
		return Plugin{}, err
	}
	if err := os.RemoveAll(tmp); err != nil {
		return Plugin{}, fmt.Errorf("install the plugin: %w", err)
	}
	p.Dir = target
	return p, nil
}

// needsFolder are the texts of an install of one manifest file of a type that needs more files.
var needsFolder = map[Type]string{
	TypeWASMRule: "A WASM rule needs its own folder with plugin.yaml and its module.",
	TypeProgram:  "A connection program needs its own folder with plugin.yaml and its executable.",
}

// manifestFolder makes the folder <tmp>/src/<name> with the manifest file at path as its plugin.yaml. The name
// comes from the manifest, so the name check of the validation compares the manifest with itself.
func manifestFolder(tmp, path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", domain.Errorf(domain.KindInvalid, "Give the path of a plugin folder or of a plugin.yaml file.", "The plugin file cannot be read.")
	}
	m, problems := parseManifest(data, "")
	if text, ok := needsFolder[m.Type]; ok {
		return "", &ProblemsError{Problems: []Problem{{Text: text, Fix: "Install the plugin folder."}}}
	}
	name := m.Name
	if !namePattern.MatchString(name) {
		if len(problems) == 0 {
			problems = []Problem{missingKey("name")}
		}
		return "", &ProblemsError{Problems: problems}
	}
	dir := filepath.Join(tmp, "src", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("install the plugin: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), data, 0o600); err != nil {
		return "", fmt.Errorf("install the plugin: %w", err)
	}
	return dir, nil
}

// checkInstalledProfiles makes a mapping plugin not valid if its profile name is the name of a built-in
// profile or of the profile of another installed plugin. The installed plugin with the same name is left out: a
// replace replaces it, and an install with no replace fails with plugin-exists.
func (h *Host) checkInstalledProfiles(p *Plugin, replace bool) error {
	if p.Manifest.Type != TypeMapping {
		return nil
	}
	folder, err := h.Scan()
	if err != nil {
		return err
	}
	var taken []string
	for _, other := range folder.Plugins {
		if other.Valid() && other.Manifest.Type == TypeMapping && other.Name != p.Name {
			taken = append(taken, other.Profile.Name)
		}
	}
	all := []Plugin{*p}
	if err := checkProfileNames(all, taken); err != nil {
		return err
	}
	*p = all[0]
	return nil
}

// copyFolder copies the regular files of src to dst with their permissions. A validated folder has no links.
func copyFolder(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("copy the plugin: %w", err)
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return fmt.Errorf("copy the plugin: %w", err)
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if !d.Type().IsRegular() {
			return domain.Errorf(domain.KindConflict, "Run the install again.", "The plugin files changed during the install.")
		}
		return copyPluginFile(path, target)
	})
}

func copyPluginFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("copy the plugin: %w", err)
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil {
		return fmt.Errorf("copy the plugin: %w", err)
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return fmt.Errorf("copy the plugin: %w", err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return fmt.Errorf("copy the plugin: %w", err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("copy the plugin: %w", err)
	}
	return nil
}

// replaceFolder renames src to target. An existing target moves into tmp first, and it comes back if the
// rename of src fails.
func replaceFolder(src, target, tmp string) error {
	old := filepath.Join(tmp, "old")
	hadOld := false
	if err := os.Rename(target, old); err == nil {
		hadOld = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("replace the installed plugin: %w", err)
	}
	if err := os.Rename(src, target); err != nil {
		if hadOld {
			err = errors.Join(err, os.Rename(old, target))
		}
		return fmt.Errorf("install the plugin: %w", err)
	}
	if hadOld {
		if err := os.RemoveAll(old); err != nil {
			return fmt.Errorf("delete the replaced plugin: %w", err)
		}
	}
	return nil
}
