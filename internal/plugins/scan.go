package plugins

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Limits of a plugin folder (section 5.11.1).
const (
	maxFiles      = 200
	maxFolderSize = 512 << 20
	maxModuleSize = 64 << 20
)

var (
	namePattern    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)
	versionPattern = regexp.MustCompile(`^[A-Za-z0-9.+-]{1,32}$`)
	yamlLine       = regexp.MustCompile(`line (\d+)`)
)

// scan reads each plugin of the folder dir. A folder that does not exist has no plugins. Items whose name starts
// with "." are temporary folders of an install or a removal, so the scan skips them.
func scan(dir string, checks map[Type]Check) (Folder, error) {
	out := Folder{Dir: dir, Plugins: []Plugin{}, Problems: []Problem{}}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return Folder{}, fmt.Errorf("read the plugin folder %s: %w", dir, err)
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if !utf8.ValidString(name) || hasControl(name, false) {
			out.Problems = append(out.Problems, Problem{Path: strconv.QuoteToASCII(name),
				Text: "An item of the plugin folder has a name with a control character.", Fix: "Rename the item, or move it out of the plugin folder."})
			continue
		}
		if e.Type()&fs.ModeSymlink != 0 {
			out.Problems = append(out.Problems, Problem{Path: name, Text: name + " is a link. The plugin folder cannot contain links.",
				Fix: "Replace the link with a copy of the plugin folder."})
			continue
		}
		if !e.IsDir() || !hasManifest(filepath.Join(dir, name)) {
			out.Problems = append(out.Problems, notAPlugin(name, e.IsDir()))
			continue
		}
		out.Plugins = append(out.Plugins, load(filepath.Join(dir, name), name, checks))
	}
	if err := checkProfileNames(out.Plugins, nil); err != nil {
		return Folder{}, err
	}
	return out, nil
}

func hasManifest(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ManifestFile))
	return err == nil
}

func notAPlugin(name string, isDir bool) Problem {
	fix := "Move the file out of the plugin folder."
	if isDir {
		fix = "Add a plugin.yaml file to the folder, or move the folder out of the plugin folder."
	}
	return Problem{Path: name, Text: name + " is not a plugin. A plugin needs its own folder with a plugin.yaml file.", Fix: fix}
}

// load reads and validates the plugin in dir. name is the name that the manifest must have. checks validate the
// keys of the rule types.
func load(dir, name string, checks map[Type]Check) Plugin {
	p := Plugin{Name: name, Dir: dir}
	manifest, err := readManifest(dir)
	if errors.Is(err, fs.ErrNotExist) {
		p.Problems = []Problem{{Text: "plugin.yaml is missing.", Fix: "Add a plugin.yaml file to the folder."}}
		return p
	}
	var manifestProblems []Problem
	if err == nil {
		p.Manifest, manifestProblems = parseManifest(manifest, name)
	}
	module := localPath(p.Manifest.Module)
	files, problems := readFiles(dir, func(rel string) bool {
		return rel == ManifestFile || (p.Manifest.Type == TypeWASMRule && rel == module)
	})
	p.Problems = append(problems, manifestProblems...)
	if len(p.Problems) > 0 {
		return p
	}
	// The hash and the load must use the same bytes, so a manifest that changed between the two reads is a problem.
	if !bytes.Equal(files.kept[ManifestFile], manifest) {
		p.Problems = []Problem{{Text: "plugin.yaml changed during the scan.", Fix: "Wait until the copy of the files ends, then try again."}}
		return p
	}
	p.Problems = checkType(&p, files)
	if check := checks[p.Manifest.Type]; check != nil && len(p.Problems) == 0 {
		p.Problems = check(p)
	}
	if len(p.Problems) == 0 {
		p.Hash = files.hash()
	}
	return p
}

// readManifest reads plugin.yaml if it is a regular file. A link or another file gives no error and no data:
// the scan of the folder gives its problem.
func readManifest(dir string) ([]byte, error) {
	path := filepath.Join(dir, ManifestFile)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errNotRegular
	}
	return os.ReadFile(path)
}

var errNotRegular = errors.New("not a regular file")

// localPath returns the clean path with "/" of a manifest path that stays in the folder, or "".
func localPath(path string) string {
	if path == "" || !filepath.IsLocal(path) {
		return ""
	}
	return filepath.ToSlash(filepath.Clean(path))
}

// folderFiles holds the hash of each regular file of a plugin folder, and the bytes of the files that the
// host loads. The host reads each file one time, so the hash and the load use the same bytes.
type folderFiles struct {
	hashes map[string]string
	sizes  map[string]int64
	modes  map[string]fs.FileMode
	kept   map[string][]byte
}

// hash returns the plugin hash: the SHA-256 hash of two lines for each file, sorted by path. The lines are
// the relative path with "/" as the separator and the hex SHA-256 hash of the file. Each line ends with "\n".
func (f folderFiles) hash() string {
	paths := make([]string, 0, len(f.hashes))
	for p := range f.hashes {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	h := sha256.New()
	for _, p := range paths {
		_, _ = io.WriteString(h, p+"\n"+f.hashes[p]+"\n")
	}
	return hex.EncodeToString(h.Sum(nil))
}

// readFiles hashes each file of dir. keep selects the files whose bytes it keeps.
func readFiles(dir string, keep func(rel string) bool) (folderFiles, []Problem) {
	files := folderFiles{hashes: map[string]string{}, sizes: map[string]int64{}, modes: map[string]fs.FileMode{}, kept: map[string][]byte{}}
	var total int64
	var problems []Problem
	tooLarge := Problem{Text: "The folder has more than 200 files or more than 512 MB.", Fix: "Remove the files that the plugin does not need."}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			problems = append(problems, Problem{Text: rel + " is a link. A plugin can contain only regular files.", Fix: "Replace the link with the file."})
			return nil
		}
		if !d.Type().IsRegular() {
			problems = append(problems, Problem{Text: rel + " is not a regular file. A plugin can contain only regular files.", Fix: "Remove the file."})
			return nil
		}
		if len(files.hashes) >= maxFiles {
			return errTooLarge
		}
		sum, size, data, mode, err := readFile(path, keep(rel), maxFolderSize-total)
		if errors.Is(err, errTooLarge) {
			return err
		}
		if err != nil {
			problems = append(problems, Problem{Text: rel + " cannot be read.", Fix: "Give your user the permission to read the file."})
			return nil
		}
		total += size
		files.hashes[rel], files.sizes[rel], files.modes[rel] = sum, size, mode
		if data != nil {
			files.kept[rel] = data
		}
		return nil
	})
	if errors.Is(err, errTooLarge) {
		return files, []Problem{tooLarge}
	}
	if err != nil {
		return files, []Problem{{Text: "The plugin folder cannot be read.", Fix: "Give your user the permission to read the folder and its files."}}
	}
	return files, problems
}

var errTooLarge = errors.New("the plugin folder is too large")

// readFile hashes one file of at most limit bytes. It keeps the bytes if keep is true.
func readFile(path string, keep bool, limit int64) (sum string, size int64, data []byte, mode fs.FileMode, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, nil, 0, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return "", 0, nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return "", 0, nil, 0, errNotRegular
	}
	h := sha256.New()
	var w io.Writer = h
	var buf bytes.Buffer
	if keep {
		w = io.MultiWriter(h, &buf)
	}
	n, err := io.Copy(w, io.LimitReader(f, limit+1))
	if err != nil {
		return "", 0, nil, 0, err
	}
	if n > limit {
		return "", 0, nil, 0, errTooLarge
	}
	if keep {
		data = buf.Bytes()
	}
	return hex.EncodeToString(h.Sum(nil)), n, data, info.Mode(), nil
}

// keysOfType are the manifest keys that only some types can have.
var keysOfType = map[string][]Type{
	"profile":     {TypeMapping},
	"rule":        {TypeYAMLRule, TypeWASMRule},
	"module":      {TypeWASMRule},
	"executable":  {TypeProgram},
	"permissions": {TypeProgram},
	"produces":    {TypeProgram},
}

var commonKeys = []string{"format", "name", "type", "version", "description"}

// parseManifest decodes plugin.yaml one key at a time, so that each problem can name its key.
func parseManifest(data []byte, folder string) (Manifest, []Problem) {
	if p, ok := checkEncoding(data); !ok {
		return Manifest{}, []Problem{p}
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return Manifest{}, []Problem{notValidYAML(err.Error(), 0)}
	}
	if problems := checkTexts(&doc); len(problems) > 0 {
		return Manifest{}, problems
	}
	var m Manifest
	var problems []Problem
	present := map[string]bool{}
	if doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 {
		root := doc.Content[0]
		if root.Kind != yaml.MappingNode {
			return Manifest{}, []Problem{notValidYAML("", root.Line)}
		}
		for i := 0; i+1 < len(root.Content); i += 2 {
			key, value := root.Content[i], root.Content[i+1]
			if present[key.Value] {
				return Manifest{}, []Problem{notValidYAML("", key.Line)}
			}
			present[key.Value] = true
			if p, ok := decodeKey(&m, key.Value, value); !ok {
				problems = append(problems, p)
			}
		}
	}
	problems = append(problems, checkCommon(m, present, folder)...)
	if typeKnown(m.Type) {
		for _, key := range sortedKeys(keysOfType) {
			allowed := slices.Contains(keysOfType[key], m.Type)
			if present[key] && !allowed {
				problems = append(problems, Problem{Text: fmt.Sprintf("A %s plugin cannot have the key %s.", m.Type, key), Fix: "Remove the key."})
			}
			if !present[key] && allowed {
				problems = append(problems, missingKey(key))
			}
		}
	}
	return m, problems
}

// checkEncoding checks that plugin.yaml is UTF-8 text with no control character other than a line break or a
// tab. The YAML parser gives no line for such a character.
func checkEncoding(data []byte) (Problem, bool) {
	if !utf8.Valid(data) {
		return Problem{Text: "plugin.yaml is not UTF-8 text.", Fix: "Save plugin.yaml with the encoding UTF-8."}, false
	}
	line := 1
	for _, r := range string(data) {
		switch {
		case r == '\n':
			line++
		case r != '\r' && r != '\t' && unicode.Is(unicode.Cc, r):
			return Problem{Text: fmt.Sprintf("plugin.yaml has a control character at line %d.", line), Fix: "Remove the character."}, false
		}
	}
	return Problem{}, true
}

// multilineKeys are the manifest keys whose text can have line breaks and tabs.
var multilineKeys = []string{"rule.query"}

// checkTexts rejects each key and each text of the manifest with a control or format character, for example a
// line break, ESC, or U+202E (section 5.11.1). Such a character can make a text show a false line in the trust
// dialog or in a terminal. Only the keys of multilineKeys can have line breaks and tabs.
func checkTexts(doc *yaml.Node) []Problem {
	var problems []Problem
	add := func(p Problem) {
		if !slices.Contains(problems, p) {
			problems = append(problems, p)
		}
	}
	var walk func(n *yaml.Node, path string)
	walk = func(n *yaml.Node, path string) {
		switch n.Kind {
		case yaml.DocumentNode, yaml.SequenceNode:
			for _, c := range n.Content {
				walk(c, path)
			}
		case yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				key := n.Content[i].Value
				if hasControl(key, false) {
					add(Problem{Text: fmt.Sprintf("plugin.yaml has a key with a control character at line %d.", n.Content[i].Line), Fix: "Correct the name of the key."})
					continue
				}
				walk(n.Content[i+1], strings.TrimPrefix(path+"."+key, "."))
			}
		case yaml.ScalarNode:
			multiline := slices.Contains(multilineKeys, path)
			if !hasControl(n.Value, multiline) {
				return
			}
			if multiline {
				add(Problem{Text: path + " in plugin.yaml has a control character.", Fix: "Remove the character. Only line breaks and tabs are allowed."})
				return
			}
			add(Problem{Text: path + " in plugin.yaml has a line break or another control character.",
				Fix: "Write the text on one line with no control characters. Do not use | or > for this text."})
		}
	}
	walk(doc, "")
	return problems
}

// hasControl reports whether text has a control character (Cc) or a format character (Cf). multiline allows line
// breaks and tabs.
func hasControl(text string, multiline bool) bool {
	return strings.ContainsFunc(text, func(r rune) bool {
		if multiline && (r == '\n' || r == '\r' || r == '\t') {
			return false
		}
		return unicode.In(r, unicode.Cc, unicode.Cf)
	})
}

func notValidYAML(msg string, line int) Problem {
	fix := "Correct the YAML at that line."
	if m := yamlLine.FindStringSubmatch(msg); m != nil {
		return Problem{Text: "plugin.yaml is not valid YAML (line " + m[1] + ").", Fix: fix}
	}
	if line > 0 {
		return Problem{Text: fmt.Sprintf("plugin.yaml is not valid YAML (line %d).", line), Fix: fix}
	}
	return Problem{Text: "plugin.yaml is not valid YAML.", Fix: "Correct the YAML."}
}

// decodeKey decodes one top-level key into m. It returns false with the problem of an unknown key or a value
// of the wrong type.
func decodeKey(m *Manifest, key string, value *yaml.Node) (Problem, bool) {
	var err error
	switch key {
	case "format":
		err = value.Decode(&m.Format)
	case "name":
		err = value.Decode(&m.Name)
	case "type":
		err = value.Decode(&m.Type)
	case "version":
		err = value.Decode(&m.Version)
	case "description":
		err = value.Decode(&m.Description)
	case "profile":
		m.Profile = *value
	case "rule":
		m.Rule = *value
	case "module":
		err = value.Decode(&m.Module)
	case "executable":
		err = value.Decode(&m.Executable)
	case "permissions":
		err = value.Decode(&m.Permissions)
	case "produces":
		err = value.Decode(&m.Produces)
	default:
		return UnknownKey(key), false
	}
	if err != nil {
		return Problem{Text: "The key " + key + " in plugin.yaml has a value of the wrong type.", Fix: "Correct the value of the key."}, false
	}
	return Problem{}, true
}

func checkCommon(m Manifest, present map[string]bool, folder string) []Problem {
	var problems []Problem
	if m.Format != Format {
		problems = append(problems, Problem{Text: "plugin.yaml does not have format: ccd-plugin/1.", Fix: "Add format: ccd-plugin/1 to plugin.yaml."})
	}
	switch {
	case !present["name"]:
		problems = append(problems, missingKey("name"))
	case !namePattern.MatchString(m.Name):
		problems = append(problems, Problem{Text: "The name in plugin.yaml must have 1 to 48 characters: a lowercase letter, then lowercase letters, digits, or _.", Fix: "Correct the name, for example name: nat_gateway_cost."})
	case m.Name != folder:
		problems = append(problems, Problem{Text: "The name in plugin.yaml must equal the folder name " + folder + ".", Fix: "Rename the folder or the plugin."})
	}
	switch {
	case !present["type"]:
		problems = append(problems, missingKey("type"))
	case !typeKnown(m.Type):
		problems = append(problems, Problem{Text: "plugin.yaml has an unknown type.", Fix: "Use the type mapping, yaml_rule, wasm_rule, or connector_program."})
	}
	switch {
	case !present["version"]:
		problems = append(problems, missingKey("version"))
	case !versionPattern.MatchString(m.Version):
		problems = append(problems, Problem{Text: "The version in plugin.yaml must have 1 to 32 characters: letters, digits, ., +, and -.", Fix: "Correct the version, for example version: 1.0.0."})
	}
	switch n := len([]rune(strings.TrimSpace(m.Description))); {
	case !present["description"]:
		problems = append(problems, missingKey("description"))
	case n < 1 || n > 200:
		problems = append(problems, Problem{Text: "The description in plugin.yaml must have 1 to 200 characters.", Fix: "Write one sentence that says what the plugin does."})
	}
	return problems
}

func typeKnown(t Type) bool {
	return t == TypeMapping || t == TypeYAMLRule || t == TypeWASMRule || t == TypeProgram
}

var missingFixes = map[string]string{
	"name":        "Add the name, for example name: nat_gateway_cost.",
	"type":        "Add the type, for example type: yaml_rule.",
	"version":     "Add the version, for example version: 1.0.0.",
	"description": "Add the description: one sentence that says what the plugin does.",
	"profile":     "Add the profile, with the keys of an exported mapping profile.",
	"rule":        "Add the rule definition.",
	"module":      "Add the module, for example module: rule.wasm.",
	"executable":  "Add the executable, for example executable: ccd-cmdb.",
	"permissions": "Add the permissions: what the program reads, in plain words.",
	"produces":    "Add produces, for example produces: [inventory].",
}

func missingKey(key string) Problem {
	return Problem{Text: "plugin.yaml has no " + key + ".", Fix: missingFixes[key]}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// checkType validates the keys of the type of a manifest with no problem.
func checkType(p *Plugin, files folderFiles) []Problem {
	switch p.Manifest.Type {
	case TypeMapping:
		return checkProfile(p)
	case TypeWASMRule:
		return checkModule(p, files)
	case TypeProgram:
		return checkProgram(p.Manifest, files)
	}
	return nil
}

func checkModule(p *Plugin, files folderFiles) []Problem {
	module := p.Manifest.Module
	rel, problem, ok := fileInFolder("module", module, files)
	if !ok {
		return []Problem{problem}
	}
	if files.sizes[rel] > maxModuleSize {
		return []Problem{{Text: "The module " + module + " is larger than 64 MB.", Fix: "Make the module smaller."}}
	}
	p.Module = files.kept[rel]
	return nil
}

func checkProgram(m Manifest, files folderFiles) []Problem {
	var problems []Problem
	rel, problem, ok := fileInFolder("executable", m.Executable, files)
	switch {
	case !ok:
		problems = append(problems, problem)
	case runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(m.Executable), ".exe"):
		problems = append(problems, Problem{Text: "On Windows, the executable in plugin.yaml must end with .exe.", Fix: "Install a version of the program for Windows."})
	case runtime.GOOS != "windows" && files.modes[rel]&0o111 == 0:
		problems = append(problems, Problem{Text: m.Executable + " is not executable.", Fix: "Run chmod +x on the file."})
	}
	if !linesOK(m.Permissions, 1, 10) {
		problems = append(problems, Problem{Text: "plugin.yaml must have 1 to 10 permissions, each with 1 to 200 characters.", Fix: "Write what the program reads, in plain words, one line for each permission."})
	}
	if !producesOK(m.Produces) {
		problems = append(problems, Problem{Text: "produces in plugin.yaml must have 1 to 3 of billing, metrics, and inventory, each one time.", Fix: "Correct produces, for example produces: [inventory]."})
	}
	return problems
}

var pathExamples = map[string]string{"module": "module: rule.wasm.", "executable": "executable: ccd-cmdb."}

// fileInFolder checks that the manifest path of key is a local path of a regular file of the folder.
func fileInFolder(key, path string, files folderFiles) (rel string, problem Problem, ok bool) {
	rel = localPath(path)
	if rel == "" {
		return "", Problem{Text: "The " + key + " path in plugin.yaml must stay inside the plugin folder.", Fix: "Use a path in the folder, for example " + pathExamples[key]}, false
	}
	if _, found := files.hashes[rel]; !found {
		return "", Problem{Text: "The " + key + " " + path + " is not in the folder.", Fix: "Copy the file into the folder."}, false
	}
	return rel, Problem{}, true
}

func linesOK(lines []string, lo, hi int) bool {
	if len(lines) < lo || len(lines) > hi {
		return false
	}
	for _, l := range lines {
		if n := len([]rune(strings.TrimSpace(l))); n < 1 || n > 200 {
			return false
		}
	}
	return true
}

func producesOK(kinds []string) bool {
	if len(kinds) < 1 || len(kinds) > 3 {
		return false
	}
	seen := map[string]bool{}
	for _, k := range kinds {
		if seen[k] || (k != "billing" && k != "metrics" && k != "inventory") {
			return false
		}
		seen[k] = true
	}
	return true
}
