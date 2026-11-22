// Package plugins is the plugin host (section 5.11). It scans <config>/plugins/, validates the manifests,
// computes the plugin hash, installs and removes plugins, and keeps the trust state of each workspace.
//
// The API for the rule and program packages:
//
//	h := plugins.New(configDir, map[plugins.Type]plugins.Check{plugins.TypeYAMLRule: ..., plugins.TypeWASMRule: ...})
//	h.Rules(ctx, store)    // []Status: each valid yaml_rule and wasm_rule plugin with its state (on, off, or changed)
//	h.Programs(ctx, store) // []Status: each valid connector_program plugin with its state
//	h.Load(ctx, store, n)  // Status of one plugin that must be on: a domain error if it is not, ErrChanged if its files changed
//
// Rules and Load scan the folder again and compute the hash, so the files and the hash of a Status are the files
// that the caller loads. A Status with State on has the pinned hash. Programs, RulesToRead, and LoadToRead are
// reads: they use the last scan while the size, the time, and the name of each file stay the same.
package plugins

import (
	"time"

	"gopkg.in/yaml.v3"

	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// Type is the manifest type of a plugin.
type Type string

const (
	TypeMapping  Type = "mapping"
	TypeYAMLRule Type = "yaml_rule"
	TypeWASMRule Type = "wasm_rule"
	TypeProgram  Type = "connector_program"
)

// IsRule reports whether plugins of the type are rules of the analysis run.
func (t Type) IsRule() bool { return t == TypeYAMLRule || t == TypeWASMRule }

// State is the trust state of a plugin in one workspace (section 5.11.2).
type State string

const (
	StateOn      State = "on"
	StateOff     State = "off"
	StateChanged State = "changed"
	StateInvalid State = "invalid"
)

// Format is the only manifest format.
const Format = "ccd-plugin/1"

// ManifestFile is the name of the manifest in a plugin folder.
const ManifestFile = "plugin.yaml"

// Texts of section 5.11.2, section 5.11.4, and section 10.6.
const (
	ReasonChanged     = "The files of this plugin changed after you enabled it. Enable it again to trust the new files."
	RuleReasonOff     = "The plugin is off. Enable it in Settings > Plugins."
	RuleReasonChanged = "The plugin files changed. Enable the plugin again in Settings > Plugins."
	TrustTextRule     = "This rule runs in a sandbox. It can read your cost data but cannot send it anywhere."
	TrustTextProgram  = "This program is third-party code. It runs with your user permissions and can send data over the network. The tool cannot limit its requests."
)

// Problem is a validation problem of a plugin, or an item of the plugin folder that is not a plugin. Path is set
// only for an item of the folder. Text names the file and the key and never quotes the contents of a file.
type Problem struct {
	Path string `json:"path,omitempty"`
	Text string `json:"text"`
	Fix  string `json:"fix"`
}

// Manifest is the content of plugin.yaml (section 5.11.1). Profile and Rule stay YAML nodes: the mapping
// validation and the rule packages decode them. A key that the manifest does not have is a zero node.
type Manifest struct {
	Format      string
	Name        string
	Type        Type
	Version     string
	Description string
	Profile     yaml.Node
	Rule        yaml.Node
	Module      string
	Executable  string
	Permissions []string
	Produces    []string
}

// Plugin is one folder of <config>/plugins/ after a scan. A plugin with problems is not valid: it does not load,
// and its Hash is empty.
type Plugin struct {
	// Name is the folder name.
	Name     string
	Dir      string
	Manifest Manifest
	// Hash is the hex plugin hash of section 5.11.1.
	Hash string
	// Module holds the bytes of the WASM module that the hash used. It is set only for a wasm_rule.
	Module []byte
	// Profile is the parsed profile of a mapping plugin.
	Profile  mappings.Profile
	Problems []Problem
}

// Valid reports whether the plugin has no problem.
func (p Plugin) Valid() bool { return len(p.Problems) == 0 }

// ID returns the ID of the rule, the connector, or the profile of the plugin.
func (p Plugin) ID() string { return ID(p.Name) }

// ID returns the ID of the plugin with the name: custom.<name>.
func ID(name string) string { return "custom." + name }

// Check validates the type-specific keys of a valid manifest, for example the rule key of a yaml_rule. The rule
// packages give one for each rule type. It returns no problem for a valid plugin.
type Check func(p Plugin) []Problem

// Status is a plugin with its trust state in one workspace.
type Status struct {
	Plugin
	State State
	// Reason is ReasonChanged for the state changed, and the first problem for the state invalid.
	Reason    string
	EnabledAt *time.Time
}

// Folder is the result of a scan of the plugin folder.
type Folder struct {
	Dir      string
	Plugins  []Plugin
	Problems []Problem
}

// UnknownKey returns the problem of an unknown key. key is the full path, for example rule.querry.
func UnknownKey(key string) Problem {
	return Problem{Text: "plugin.yaml has the unknown key " + key + ".", Fix: "Remove the key or correct its name."}
}
