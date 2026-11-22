package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
)

// PluginType is the manifest type of a plugin (section 5.11).
type PluginType string

const (
	PluginMapping  PluginType = "mapping"
	PluginYAMLRule PluginType = "yaml_rule"
	PluginWASMRule PluginType = "wasm_rule"
	PluginProgram  PluginType = "connector_program"
)

func (PluginType) Values() []PluginType {
	return []PluginType{PluginMapping, PluginYAMLRule, PluginWASMRule, PluginProgram}
}

// PluginState is the trust state of a plugin in the workspace (section 5.11.2).
type PluginState string

const (
	PluginOn      PluginState = "on"
	PluginOff     PluginState = "off"
	PluginChanged PluginState = "changed"
	PluginInvalid PluginState = "invalid"
)

func (PluginState) Values() []PluginState {
	return []PluginState{PluginOn, PluginOff, PluginChanged, PluginInvalid}
}

// PluginProblem is one problem of a plugin, with its fix.
type PluginProblem struct {
	Text string `json:"text" doc:"Names the file and the key. Never quotes the contents of a file."`
	Fix  string `json:"fix"`
}

// FolderProblem is an item of the plugin folder that is not a plugin.
type FolderProblem struct {
	Path string `json:"path" doc:"The name of the item in the plugin folder, for example \"notes.txt\"."`
	Text string `json:"text"`
	Fix  string `json:"fix"`
}

// Plugin is one installed plugin with its state in this workspace.
type Plugin struct {
	Name        string              `json:"name"`
	Type        PluginType          `json:"type"`
	Version     string              `json:"version" doc:"Empty when the manifest has no valid version."`
	Description string              `json:"description"`
	State       PluginState         `json:"state" doc:"A mapping profile is on when it is valid. It needs no enable."`
	Reason      string              `json:"reason" doc:"The reason of the state changed, or the first problem of the state invalid. Empty for the other states."`
	Problems    []PluginProblem     `json:"problems" doc:"Each problem of an invalid plugin."`
	SHA256      string              `json:"sha256" doc:"The current plugin hash. An enable sends it back. Empty for an invalid plugin."`
	EnabledAt   *time.Time          `json:"enabled_at,omitempty" doc:"The time of the last enable."`
	RuleID      string              `json:"rule_id,omitempty" doc:"The rule ID of a rule plugin, for example \"custom.nat_gateway_cost\"."`
	ConnectorID string              `json:"connector_id,omitempty" doc:"The connector ID of a program, for example \"custom.cmdb\"."`
	Permissions []string            `json:"permissions,omitempty" doc:"What a program says that it reads, in plain words."`
	Produces    []domain.ImportKind `json:"produces,omitempty" doc:"The kinds of the files that a fetch of a program can write."`
	ProfileID   string              `json:"profile_id,omitempty" doc:"The mapping profile ID of a mapping plugin."`
	ProfileName string              `json:"profile_name,omitempty" doc:"The name of the mapping profile of a mapping plugin."`
	TrustText   string              `json:"trust_text" doc:"The text of the enable dialog (section 10.6). Empty for a mapping."`
}

// PluginDetail is one plugin with the definition of its rule.
type PluginDetail struct {
	Plugin
	Query  string      `json:"query,omitempty" doc:"The SQL query of a YAML rule."`
	Params []RuleParam `json:"params,omitempty" doc:"The limits of a valid rule plugin with their values in this workspace."`
}

// PluginList is the plugin folder with its plugins, sorted by name.
type PluginList struct {
	Folder   string          `json:"folder" doc:"The path of the plugin folder."`
	Plugins  []Plugin        `json:"plugins"`
	Problems []FolderProblem `json:"problems" doc:"The items of the folder that are not plugins."`
}

// PluginChange enables or disables a plugin in this workspace.
type PluginChange struct {
	Enabled bool   `json:"enabled"`
	SHA256  string `json:"sha256,omitempty" doc:"The plugin hash that the enable dialog showed. Necessary for an enable."`
}

// PluginUpdate is the answer to a change of a plugin.
type PluginUpdate struct {
	Plugin PluginDetail `json:"plugin"`
	Job    *Job         `json:"job,omitempty" doc:"The analysis run that the change of a rule plugin started. Absent when the workspace has no data."`
}

// PluginRemoval is the answer to the removal of a plugin.
type PluginRemoval struct {
	DeletedConnections int  `json:"deleted_connections" minimum:"0" doc:"The connections of a program that the removal marked as deleted."`
	Job                *Job `json:"job,omitempty" doc:"The analysis run that the removal of a rule plugin started. Absent when the workspace has no data."`
}

type pluginPath struct {
	Name string `path:"name" pattern:"^[a-z][a-z0-9_]{0,47}$" doc:"The plugin name, for example \"nat_gateway_cost\"."`
}

type pluginChangeInput struct {
	Name string `path:"name" pattern:"^[a-z][a-z0-9_]{0,47}$" doc:"The plugin name, for example \"nat_gateway_cost\"."`
	Body PluginChange
}

type pluginListOutput struct{ Body PluginList }
type pluginOutput struct{ Body PluginDetail }
type pluginUpdateOutput struct{ Body PluginUpdate }
type pluginRemovalOutput struct{ Body PluginRemoval }

func registerPlugins(api huma.API, s *server) {
	huma.Register(api, operation(http.MethodGet, "/plugins", "list-plugins", "Plugins",
		"List plugins",
		"Scans the plugin folder and returns each plugin with its state in this workspace, sorted by name, and the items of the folder that are not plugins.", nil),
		s.listPlugins)
	huma.Register(api, operation(http.MethodGet, "/plugins/{name}", "get-plugin", "Plugins",
		"Get a plugin",
		"One plugin with its state. A YAML rule also has its query and its limits. A WASM rule has its limits. 404 with the type plugin-not-found for an unknown name.",
		[]int{http.StatusNotFound}),
		s.getPlugin)
	huma.Register(api, operation(http.MethodPut, "/plugins/{name}", "change-plugin", "Plugins",
		"Enable or disable a plugin",
		"Enables a plugin in this workspace with the hash that the enable dialog showed, or disables it. A change of a rule plugin starts an analysis run. "+
			"404 plugin-not-found. 409 plugin-changed when the hash is not the current hash. 422 plugin-invalid, plugin-no-enable for a mapping, or plugin-start-failed when a program does not start. "+
			"403 local-files-off for a program on a server that does not bind to 127.0.0.1.",
		[]int{http.StatusForbidden, http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity}),
		s.changePlugin)
	huma.Register(api, operation(http.MethodDelete, "/plugins/{name}", "remove-plugin", "Plugins",
		"Remove a plugin",
		"Deletes the plugin folder. The findings and the rule settings of a rule stay, and the removal of a rule starts an analysis run. The connections of a program are marked as deleted, and their imports stay.",
		[]int{http.StatusNotFound}),
		s.removePlugin)
}

// PluginOf gives a plugin the fields of the API.
func PluginOf(st plugins.Status) Plugin {
	m := st.Manifest
	out := Plugin{
		Name: st.Name, Type: PluginType(m.Type), Version: m.Version, Description: m.Description, State: PluginState(st.State),
		Reason: st.Reason, Problems: []PluginProblem{}, SHA256: st.Hash, EnabledAt: st.EnabledAt,
	}
	for _, p := range st.Problems {
		out.Problems = append(out.Problems, PluginProblem{Text: p.Text, Fix: p.Fix})
	}
	if !st.Valid() {
		return out
	}
	switch m.Type {
	case plugins.TypeYAMLRule, plugins.TypeWASMRule:
		out.RuleID, out.TrustText = st.ID(), plugins.TrustTextRule
	case plugins.TypeProgram:
		out.ConnectorID, out.Permissions, out.TrustText = st.ID(), m.Permissions, plugins.TrustTextProgram
		for _, k := range m.Produces {
			out.Produces = append(out.Produces, domain.ImportKind(k))
		}
	case plugins.TypeMapping:
		out.ProfileID, out.ProfileName = st.ID(), st.Profile.Name
	}
	return out
}

func (s *server) listPlugins(ctx context.Context, _ *struct{}) (*pluginListOutput, error) {
	folder, all, err := s.Plugins.List(ctx, s.Store)
	if err != nil {
		return nil, problemOf(err)
	}
	s.programsChanged(all)
	out := &pluginListOutput{Body: PluginList{Folder: folder.Dir, Plugins: make([]Plugin, len(all)), Problems: []FolderProblem{}}}
	for i, st := range all {
		out.Body.Plugins[i] = PluginOf(st)
	}
	for _, p := range folder.Problems {
		out.Body.Problems = append(out.Body.Problems, FolderProblem{Path: p.Path, Text: p.Text, Fix: p.Fix})
	}
	return out, nil
}

func (s *server) getPlugin(ctx context.Context, in *pluginPath) (*pluginOutput, error) {
	st, err := s.Plugins.Get(ctx, s.Store, in.Name)
	if err != nil {
		return nil, problemOf(err)
	}
	d, err := s.pluginDetail(ctx, st)
	if err != nil {
		return nil, problemOf(err)
	}
	return &pluginOutput{Body: d}, nil
}

// pluginDetail adds the query and the limits of a valid rule plugin.
func (s *server) pluginDetail(ctx context.Context, st plugins.Status) (PluginDetail, error) {
	out := PluginDetail{Plugin: PluginOf(st)}
	if !st.Valid() || !st.Manifest.Type.IsRule() {
		return out, nil
	}
	if st.Manifest.Type == plugins.TypeYAMLRule {
		var rule struct {
			Query string `yaml:"query"`
		}
		if err := st.Manifest.Rule.Decode(&rule); err != nil {
			return PluginDetail{}, fmt.Errorf("read the rule of the plugin %s: %w", st.Name, err)
		}
		out.Query = rule.Query
	}
	infos, err := s.Findings.Rules(ctx)
	if err != nil {
		return PluginDetail{}, err
	}
	out.Params = []RuleParam{}
	for _, info := range infos {
		if info.Rule.ID() != st.ID() {
			continue
		}
		r, err := ruleOf(info)
		if err != nil {
			return PluginDetail{}, err
		}
		out.Params = r.Params
	}
	return out, nil
}

func (s *server) changePlugin(ctx context.Context, in *pluginChangeInput) (*pluginUpdateOutput, error) {
	cur, err := s.Plugins.Get(ctx, s.Store, in.Name)
	if err != nil {
		return nil, problemOf(err)
	}
	var st plugins.Status
	if in.Body.Enabled {
		st, err = s.enablePlugin(ctx, cur, in.Body.SHA256)
	} else if st, err = s.Plugins.Disable(ctx, s.Store, in.Name); err != nil {
		err = problemOf(err)
	}
	if err != nil {
		return nil, err
	}
	if err := s.refreshPrograms(ctx); err != nil {
		return nil, problemOf(err)
	}
	d, err := s.pluginDetail(ctx, st)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &pluginUpdateOutput{Body: PluginUpdate{Plugin: d}}
	// An enable of a plugin that is on, or a disable of a plugin that is off, changes no result.
	if st.Manifest.Type.IsRule() && st.State != cur.State {
		if out.Body.Job, err = s.analyzeJobIfData(ctx); err != nil {
			return nil, problemOf(err)
		}
	}
	return out, nil
}

// enablePlugin pins the hash of the plugin (section 5.11.2). A program must start and describe itself, else it stays off.
func (s *server) enablePlugin(ctx context.Context, cur plugins.Status, sha256 string) (plugins.Status, error) {
	name := cur.Name
	// An invalid plugin and a mapping cannot be on, so Enable gives their own errors.
	if cur.Valid() && cur.Manifest.Type != plugins.TypeMapping {
		if sha256 == "" {
			p := NewProblem(http.StatusUnprocessableEntity, "Add the field sha256.", fixFor(http.StatusUnprocessableEntity))
			p.Type = ProblemRequestInvalid
			p.Errors = []*huma.ErrorDetail{{Location: "body.sha256", Message: "Add the field sha256."}}
			return plugins.Status{}, p
		}
		if cur.Manifest.Type == plugins.TypeProgram && !s.LocalPathImports {
			p := NewProblem(http.StatusForbidden, "A program runs on this computer, so it needs a server on 127.0.0.1.", "Start the server with --host 127.0.0.1, then enable the plugin again.")
			p.Type = connectors.ProblemLocalFilesOff
			return plugins.Status{}, p
		}
	}
	st, err := s.Plugins.Enable(ctx, s.Store, name, sha256)
	if err != nil {
		return plugins.Status{}, problemOf(err)
	}
	if st.Manifest.Type != plugins.TypeProgram || s.StartProgram == nil {
		return st, nil
	}
	if startErr := s.StartProgram(ctx, st); startErr != nil {
		if _, err := s.Plugins.Disable(ctx, s.Store, name); err != nil {
			return plugins.Status{}, problemOf(errors.Join(startErr, err))
		}
		p := NewProblem(http.StatusUnprocessableEntity, startErr.Error(), "Read the server log, or ask the author of the program.")
		if e, ok := domain.AsError(startErr); ok {
			p.Detail, p.Fix = e.Detail, e.Fix
		}
		p.Type = ProblemPluginStartFailed
		return plugins.Status{}, p
	}
	return st, nil
}

// ProblemPluginStartFailed is the type of an enable of a program whose Info fails (section 8.2).
const ProblemPluginStartFailed = "plugin-start-failed"

func (s *server) removePlugin(ctx context.Context, in *pluginPath) (*pluginRemovalOutput, error) {
	removed, err := s.Plugins.Remove(ctx, s.Store, in.Name)
	if err != nil {
		return nil, problemOf(err)
	}
	if err := s.refreshPrograms(ctx); err != nil {
		return nil, problemOf(err)
	}
	out := &pluginRemovalOutput{Body: PluginRemoval{DeletedConnections: removed.DeletedConnections}}
	if removed.Status.Valid() && removed.Status.Manifest.Type.IsRule() {
		if out.Body.Job, err = s.analyzeJobIfData(ctx); err != nil {
			return nil, problemOf(err)
		}
	}
	return out, nil
}

// refreshPrograms gives the programs to ProgramsChanged after a change of a plugin, and before a read of the
// connectors and the connections. Thus a program whose files changed leaves the connectors at once.
func (s *server) refreshPrograms(ctx context.Context) error {
	if s.ProgramsChanged == nil || s.Plugins == nil {
		return nil
	}
	list, err := s.Plugins.Programs(ctx, s.Store)
	if err != nil {
		return err
	}
	s.ProgramsChanged(list)
	return nil
}

// programsChanged gives the programs of a scan to ProgramsChanged.
func (s *server) programsChanged(all []plugins.Status) {
	if s.ProgramsChanged == nil {
		return
	}
	var list []plugins.Status
	for _, st := range all {
		if st.Valid() && st.Manifest.Type == plugins.TypeProgram {
			list = append(list, st)
		}
	}
	s.ProgramsChanged(list)
}

// analyzeJobIfData starts an analysis run when the workspace has cost data and returns its job.
func (s *server) analyzeJobIfData(ctx context.Context) (*Job, error) {
	j, err := s.analyzeIfData(ctx)
	if err != nil || j == nil {
		return nil, err
	}
	job := jobOf(*j)
	return &job, nil
}
