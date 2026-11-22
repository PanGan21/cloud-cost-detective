package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// ConnectorField is one field of the config of a connector (section 8.2).
type ConnectorField struct {
	Name      string               `json:"name" doc:"The JSON name of the field in config, for example \"url\". A secret field is not part of config: PUT /connections/{id}/secret stores it."`
	Label     string               `json:"label"`
	Type      connectors.FieldType `json:"type"`
	Default   any                  `json:"default,omitempty" doc:"The value of a missing key: a text, a list of texts, or for queries the list of the connector."`
	Help      string               `json:"help"`
	Required  bool                 `json:"required"`
	LocalPath bool                 `json:"local_path" doc:"A path on the computer of the server. A value needs a server on 127.0.0.1."`
	Options   []string             `json:"options,omitempty" doc:"The values of a select field."`
	Min       *int                 `json:"min,omitempty" doc:"The smallest value of a number field."`
	Max       *int                 `json:"max,omitempty" doc:"The largest value of a number field."`
	When      map[string][]string  `json:"when,omitempty" doc:"The field shows only for these values of other fields, for example {\"auth\": [\"access_key\"]}."`
}

// ConnectorOperation is one request that the guard of a connector permits (section 5.9.5).
type ConnectorOperation struct {
	Method string `json:"method"`
	Path   string `json:"path" doc:"The path with the placeholders <base>, <version>, and <id>."`
}

// Connector is one built-in connector.
type Connector struct {
	ID                   string               `json:"id"`
	Name                 string               `json:"name"`
	Description          string               `json:"description"`
	Permissions          []string             `json:"permissions" doc:"The read permissions in plain words."`
	AllowedOperations    []ConnectorOperation `json:"allowed_operations"`
	Produces             []domain.ImportKind  `json:"produces" doc:"The kinds of the files that a fetch writes."`
	PolicyFile           string               `json:"policy_file" doc:"The file in docs/permissions. GET /connectors/{id}/policy returns it. Empty for a program."`
	Fields               []ConnectorField     `json:"fields"`
	DefaultIntervalHours int                  `json:"default_interval_hours"`
	MaxIntervalHours     int                  `json:"max_interval_hours"`
	Group                connectors.Group     `json:"group" doc:"billing for an export connector, quick_start for a quick start from a cost API, program for a connector program that is on, else usage."`
	Program              bool                 `json:"program" doc:"True for a connector program of a plugin (section 5.11.6). Its name, description, and fields come from the program."`
	LocalAuth            []string             `json:"local_auth" doc:"The values of auth that use the sign-in of this computer. They need a server on 127.0.0.1."`
	Available            bool                 `json:"available"`
	Reason               string               `json:"reason,omitempty" doc:"Why this server cannot use the connector, for example \"Needs a server on 127.0.0.1.\""`
}

// ConnectorList is the list of the built-in connectors and the connector programs that are on.
type ConnectorList struct {
	Connectors []Connector `json:"connectors"`
}

// ConnectorPolicy is the permission policy of a connector (section 5.9.11).
type ConnectorPolicy struct {
	File string `json:"file"`
	Text string `json:"text" doc:"The Markdown text of the file."`
}

// ConnectorSetupRequest is the body of POST /connectors/{id}/setup.
type ConnectorSetupRequest struct {
	Config map[string]any `json:"config,omitempty" doc:"The fields of the connector. A missing key gets its default. An empty field shows as a placeholder in capitals, for example BUCKET. An unknown key gives 422."`
}

// SetupStep is one numbered step of the setup helper.
type SetupStep struct {
	Text string `json:"text"`
	Copy string `json:"copy,omitempty" doc:"The command or the policy to copy."`
}

// SetupFile is a file that the steps need, for example aws-read-policy.json.
type SetupFile struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// ConnectorSetup is the result of the setup helper (section 5.12.9).
type ConnectorSetup struct {
	Steps   []SetupStep  `json:"steps"`
	Files   []SetupFile  `json:"files"`
	Invalid []SetupField `json:"invalid" doc:"The fields of config whose values are not valid, for example while the user types. The steps show their placeholders."`
}

// SetupField is a field of config whose value is not valid. The message names the rule, never the value.
type SetupField struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// TestCheck is one line of a test result.
type TestCheck struct {
	State connectors.TestState `json:"state"`
	Text  string               `json:"text"`
	Fix   string               `json:"fix,omitempty" doc:"How to fix a failure or a warning."`
	Field string               `json:"field,omitempty" doc:"The field of config that a failed check names, or secret. The CLI gives the command that sets it."`
	Value string               `json:"value,omitempty" doc:"The value of field that the fix names, for example the account of the export."`
}

// ConnectionTest is the result of a test.
type ConnectionTest struct {
	Ready  bool        `json:"ready" doc:"True when no check failed. The schedule fetches only ready connections."`
	Checks []TestCheck `json:"checks"`
}

// FetchImport is one import of a fetch.
type FetchImport struct {
	ID            string             `json:"id"`
	Kind          domain.ImportKind  `json:"kind"`
	SourceName    string             `json:"source_name"`
	State         domain.ImportState `json:"state"`
	RowsNew       int64              `json:"rows_new"`
	RowsDuplicate int64              `json:"rows_duplicate"`
	RowsConflict  int64              `json:"rows_conflict"`
	RowsRejected  int64              `json:"rows_rejected"`
	Problems      []string           `json:"problems" doc:"The errors and warnings of the import that the user can act on, for example rejected rows. GET /imports/{id} has all lines."`
	Month         string             `json:"month,omitempty" doc:"The billing month of an import of a billing or quick-start connection, for example 2026-09."`
}

// FetchRun is one fetch of a connection.
type FetchRun struct {
	ID         string             `json:"id"`
	JobID      string             `json:"job_id"`
	Trigger    connectors.Trigger `json:"trigger"`
	Status     domain.JobStatus   `json:"status"`
	StartedAt  time.Time          `json:"started_at"`
	FinishedAt *time.Time         `json:"finished_at,omitempty"`
	PeriodFrom *time.Time         `json:"period_from,omitempty" doc:"The start of the period that the fetch read. Not set for a connector that reads only the current state."`
	PeriodTo   *time.Time         `json:"period_to,omitempty" doc:"The end of the period that the fetch read."`
	Imports    []FetchImport      `json:"imports"`
	Rows       map[string]int64   `json:"rows" doc:"The new rows of each kind."`
	Notes      []string           `json:"notes"`
	Error      *JobError          `json:"error,omitempty"`
}

// FetchList is the fetches of a connection, newest first.
type FetchList struct {
	Fetches []FetchRun `json:"fetches"`
}

// Connection is one saved connection (section 5.9.2).
type Connection struct {
	ID            string         `json:"id"`
	Connector     string         `json:"connector"`
	Name          string         `json:"name"`
	Config        map[string]any `json:"config" doc:"The fields of the connector. Never a secret."`
	IntervalHours int            `json:"interval_hours" doc:"The hours between two scheduled fetches. 0 means only when you run it."`
	Ready         bool           `json:"ready" doc:"True when the stored test has no failed check."`
	TestedAt      *time.Time     `json:"tested_at,omitempty"`
	TestResult    []TestCheck    `json:"test_result,omitempty" doc:"The checks of the stored test. Not set before a test and after a change."`
	HasSecret     bool           `json:"has_secret" doc:"True for a connector with a secret: a password or a token."`
	SecretSet     bool           `json:"secret_set"`
	SecretStore   KeyStore       `json:"secret_store"`
	SecretEnv     string         `json:"secret_env,omitempty" doc:"The environment variable that can hold the secret, for example CCD_SECRET_CONNECTION_<ID>_SECRET."`
	Target        string         `json:"target" doc:"The place in plain words, for example \"127.0.0.1:9090\". Empty for a connection of a program that is off when this server did not start the program."`
	ConnectorName string         `json:"connector_name,omitempty" doc:"The name of the connector, for example \"Prometheus\". For a connection of a program that is off, the name that the program gave at its last start, else the plugin name."`
	FetchedTo     *time.Time     `json:"fetched_to,omitempty" doc:"The end of the newest committed period."`
	NextFetchAt   *time.Time     `json:"next_fetch_at,omitempty" doc:"When the schedule fetches next. Not set for a connection that is not ready, not available, or has the interval 0."`
	LastFetch     *FetchRun      `json:"last_fetch,omitempty"`
	Available     bool           `json:"available"`
	Reason        string         `json:"reason,omitempty" doc:"Why this server cannot use the connection, for example \"Needs a server on 127.0.0.1.\""`
	CreatedAt     time.Time      `json:"created_at"`
	WatchedMonths []string       `json:"watched_months,omitempty" doc:"The watched months of a billing or quick-start connection, oldest first, for example 2026-08. The current month is the UTC month of the server time (section 5.12.2)."`
	SecretRemoved bool           `json:"secret_removed,omitempty" doc:"True in the answer of a change that deleted the stored secret, because the address, the sign-in type, or a field that the secret belongs to changed."`
}

// ConnectionList is the connections that are not deleted, the oldest first.
type ConnectionList struct {
	Connections []Connection `json:"connections"`
}

// ConnectionCreate is the body of POST /connections.
type ConnectionCreate struct {
	Connector     string         `json:"connector" doc:"The ID of the connector, for example \"prometheus\"."`
	Name          *string        `json:"name,omitempty" doc:"1 to 64 characters. The default is the connector name, with a number for a second connection."`
	IntervalHours *int           `json:"interval_hours,omitempty" doc:"0 to 168, for Docker 0 to 2. The default is 24, for Docker 1."`
	Config        map[string]any `json:"config,omitempty" doc:"The fields of the connector. A missing key gets its default. An unknown key gives 422."`
}

// ConnectionChange is the body of PUT /connections/{id}.
type ConnectionChange struct {
	Name          *string        `json:"name,omitempty" doc:"A missing name keeps the name."`
	IntervalHours *int           `json:"interval_hours,omitempty" doc:"A missing interval keeps the interval."`
	Config        map[string]any `json:"config,omitempty" doc:"Replaces the config. A missing config keeps the config. In a config, a missing key gets its default. An unknown key gives 422."`
}

// ConnectionSecret is the body of PUT /connections/{id}/secret.
type ConnectionSecret struct {
	Secret string `json:"secret" minLength:"1" doc:"The password or the token. The API never returns it."`
}

type connectorPath struct {
	ID string `path:"id" doc:"The connector ID, for example \"prometheus\"."`
}

type connectionPath struct {
	ID string `path:"id" doc:"The connection ID."`
}

type connectorSetupInput struct {
	ID   string `path:"id" doc:"The connector ID, for example \"aws_export\"."`
	Body ConnectorSetupRequest
}

type connectionCreateInput struct{ Body ConnectionCreate }

type connectionChangeInput struct {
	ID   string `path:"id" doc:"The connection ID."`
	Body ConnectionChange
}

type connectionSecretInput struct {
	ID   string `path:"id" doc:"The connection ID."`
	Body ConnectionSecret
}

type connectionDeleteInput struct {
	ID        string `path:"id" doc:"The connection ID."`
	Permanent bool   `query:"permanent" doc:"Delete the connection and its secret permanently at once, with no undo. ccd connections delete uses it."`
}

// FetchTrigger is the cause of a fetch that a client starts. Only the scheduler starts a fetch with the trigger schedule.
type FetchTrigger string

func (FetchTrigger) Values() []FetchTrigger {
	return []FetchTrigger{FetchTrigger(connectors.TriggerManual), FetchTrigger(connectors.TriggerCLI)}
}

type connectionFetchInput struct {
	ID      string       `path:"id" doc:"The connection ID."`
	Trigger FetchTrigger `query:"trigger" default:"manual" doc:"The cause of the fetch: manual from the UI, or cli from ccd fetch."`
}

type fetchListInput struct {
	ID    string `path:"id" doc:"The connection ID."`
	Limit int    `query:"limit" default:"20" minimum:"1" maximum:"500"`
}

type connectorListOutput struct{ Body ConnectorList }
type connectorPolicyOutput struct{ Body ConnectorPolicy }
type connectorSetupOutput struct{ Body ConnectorSetup }
type connectionListOutput struct{ Body ConnectionList }
type connectionOutput struct{ Body Connection }
type connectionTestOutput struct{ Body ConnectionTest }
type fetchListOutput struct{ Body FetchList }

func registerConnections(api huma.API, s *server) {
	huma.Register(api, operation(http.MethodGet, "/connectors", "list-connectors", "Connections",
		"List connectors",
		"The built-in connectors with their fields, permissions, and allowed operations. available is false with a reason for a connector that this server cannot use.", nil),
		s.listConnectors)
	huma.Register(api, operation(http.MethodGet, "/connectors/{id}/policy", "get-connector-policy", "Connections",
		"Get the permission policy of a connector",
		"The file of docs/permissions with the minimum read-only access for the connector (section 5.9.11).", []int{http.StatusNotFound}),
		s.getConnectorPolicy)
	huma.Register(api, operation(http.MethodPost, "/connectors/{id}/setup", "get-connector-setup", "Connections",
		"Get the setup steps of a connector",
		"The steps and the files that create the export or the access of a billing or quick-start connector, for the values of config (section 5.12.9). The request reads no external system and saves nothing. 404 for a connector with no setup steps. A field with a value that is not valid gets its placeholder, and invalid names it. 422 with the type connection-invalid for an unknown key or a value of the wrong type.",
		[]int{http.StatusNotFound, http.StatusUnprocessableEntity}),
		s.getConnectorSetup)
	huma.Register(api, operation(http.MethodGet, "/connections", "list-connections", "Connections",
		"List connections",
		"The connections that are not deleted, the oldest first. The answer never contains a secret.", nil),
		s.listConnections)
	huma.Register(api, created(operation(http.MethodPost, "/connections", "create-connection", "Connections",
		"Add a connection",
		"Saves a connection. Each missing field and each missing key of config gets its default. The request does not run a test. 422 with the type connection-invalid names each field that is not valid. 409 with the type connection-name-taken for a name in use. 403 with the type local-files-off for a connection that reads local files or uses the sign-in of this computer on a server that does not bind to 127.0.0.1.",
		[]int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity})),
		s.createConnection)
	huma.Register(api, operation(http.MethodGet, "/connections/{id}", "get-connection", "Connections",
		"Get a connection",
		"One connection that is not deleted.", []int{http.StatusNotFound}),
		s.getConnection)
	huma.Register(api, operation(http.MethodPut, "/connections/{id}", "change-connection", "Connections",
		"Change a connection",
		"Replaces the name, the interval, and the config. A missing field keeps its value. A change of config clears the stored test. A change of the address, or of auth between basic and bearer, deletes the stored secret. For a billing or quick-start connection, a change of auth, access_key_id, account, or container deletes it. The answer then has secret_removed true.",
		[]int{http.StatusForbidden, http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity}),
		s.changeConnection)
	huma.Register(api, operation(http.MethodDelete, "/connections/{id}", "delete-connection", "Connections",
		"Delete a connection",
		"Marks the connection as deleted and cancels its fetch that waits or runs. Its imports stay. POST /connections/{id}/restore undoes the delete until the next delete of a connection or the next server start. With permanent true, the connection and its secret go permanently at once.",
		[]int{http.StatusNotFound}),
		s.deleteConnection)
	huma.Register(api, operation(http.MethodPost, "/connections/{id}/restore", "restore-connection", "Connections",
		"Restore a deleted connection",
		"Undoes the latest delete of a connection. 409 with the type connection-name-taken when a connection that is not deleted has the same name.",
		[]int{http.StatusNotFound, http.StatusConflict}),
		s.restoreConnection)
	huma.Register(api, operation(http.MethodPut, "/connections/{id}/secret", "set-connection-secret", "Connections",
		"Store the secret of a connection",
		"Stores the password or the token in the OS keychain, or in secrets.yaml when no keychain is available. It clears the stored test. A secret from the environment gives 409. A connector with no secret gives 422. A billing or quick-start connection examines the form of the secret, and a wrong form gives 422.",
		[]int{http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity}),
		s.setConnectionSecret)
	huma.Register(api, operation(http.MethodDelete, "/connections/{id}/secret", "delete-connection-secret", "Connections",
		"Remove the secret of a connection",
		"Removes the stored secret and clears the stored test. A secret from the environment gives 409. A connector with no secret gives 422.",
		[]int{http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity}),
		s.deleteConnectionSecret)
	huma.Register(api, operation(http.MethodPost, "/connections/{id}/test", "test-connection", "Connections",
		"Test a connection",
		"Reads the external system and writes no data. The time limit is 60 seconds. The connection stores the result and the time. The status is 200 also when a check fails.",
		[]int{http.StatusForbidden, http.StatusNotFound}),
		s.testConnection)
	huma.Register(api, accepted(operation(http.MethodPost, "/connections/{id}/fetch", "fetch-connection", "Connections",
		"Fetch from a connection",
		"Starts a job of kind connector_fetch. With a fetch of the connection in the queue or running, the answer is that job. The result of the job has fetch_run_id.",
		[]int{http.StatusForbidden, http.StatusNotFound})),
		s.fetchConnection)
	huma.Register(api, operation(http.MethodGet, "/connections/{id}/fetches", "list-connection-fetches", "Connections",
		"List the fetches of a connection",
		"The fetches of the connection, newest first. Each fetch has its imports with their kind.", []int{http.StatusNotFound}),
		s.listConnectionFetches)
}

// connectionProblem changes an error of the connections into a Problem.
func connectionProblem(err error) error {
	var invalid *connectors.ConfigError
	if !errors.As(err, &invalid) {
		return problemOf(err)
	}
	p := NewProblem(http.StatusUnprocessableEntity, invalid.Error(), invalid.Fix())
	p.Type = connectors.ProblemInvalid
	for _, f := range invalid.Errors {
		location := "body"
		switch {
		case f.Field == "connector" || f.Field == "name" || f.Field == "interval_hours" || f.Field == "secret":
			location += "." + f.Field
		case f.Field != "":
			location += ".config." + f.Field
		default:
			location += ".config"
		}
		p.Errors = append(p.Errors, &huma.ErrorDetail{Location: location, Message: f.Text})
	}
	return p
}

func (s *server) listConnectors(ctx context.Context, _ *struct{}) (*connectorListOutput, error) {
	if err := s.refreshPrograms(ctx); err != nil {
		return nil, problemOf(err)
	}
	infos := s.Connections.Connectors()
	out := &connectorListOutput{Body: ConnectorList{Connectors: make([]Connector, len(infos))}}
	for i, c := range infos {
		d := c.Description
		ops := make([]ConnectorOperation, len(c.AllowedOperations))
		for j, op := range c.AllowedOperations {
			ops[j] = ConnectorOperation{Method: op.Method, Path: op.Path}
		}
		fields := make([]ConnectorField, len(d.Fields))
		for j, f := range d.Fields {
			fields[j] = ConnectorField{Name: f.Name, Label: f.Label, Type: f.Type, Default: f.Default, Help: f.Help, Required: f.Required, LocalPath: f.LocalPath, Options: f.Options, When: f.When}
			if f.Type == connectors.FieldNumber {
				fields[j].Min, fields[j].Max = &f.Min, &f.Max
			}
		}
		group := d.Group
		if group == "" {
			group = connectors.GroupUsage
		}
		program := group == connectors.GroupProgram
		policy := connectors.PolicyFile(c.ID)
		if program {
			policy = ""
		}
		out.Body.Connectors[i] = Connector{
			ID: c.ID, Name: d.Name, Description: d.Description, Permissions: nonNil(c.Permissions), AllowedOperations: ops,
			Produces: nonNil(c.Produces), PolicyFile: policy, Fields: fields,
			DefaultIntervalHours: d.DefaultIntervalHours, MaxIntervalHours: d.MaxIntervalHours, Group: group, LocalAuth: nonNil(d.LocalAuth),
			Available: c.Available, Reason: c.Reason, Program: program,
		}
	}
	return out, nil
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func (s *server) getConnectorPolicy(_ context.Context, in *connectorPath) (*connectorPolicyOutput, error) {
	text, err := s.Connections.Policy(in.ID)
	if err != nil {
		return nil, problemOf(err)
	}
	return &connectorPolicyOutput{Body: ConnectorPolicy{File: connectors.PolicyFile(in.ID), Text: text}}, nil
}

func (s *server) getConnectorSetup(_ context.Context, in *connectorSetupInput) (*connectorSetupOutput, error) {
	setup, err := s.Connections.Setup(in.ID, in.Body.Config)
	if err != nil {
		return nil, connectionProblem(err)
	}
	out := &connectorSetupOutput{Body: ConnectorSetup{Steps: make([]SetupStep, len(setup.Steps)), Files: make([]SetupFile, len(setup.Files)), Invalid: []SetupField{}}}
	for _, f := range setup.Invalid {
		out.Body.Invalid = append(out.Body.Invalid, SetupField{Field: f.Field, Message: f.Text})
	}
	for i, st := range setup.Steps {
		out.Body.Steps[i] = SetupStep(st)
	}
	for i, f := range setup.Files {
		out.Body.Files[i] = SetupFile(f)
	}
	return out, nil
}

func (s *server) listConnections(ctx context.Context, _ *struct{}) (*connectionListOutput, error) {
	if err := s.refreshPrograms(ctx); err != nil {
		return nil, problemOf(err)
	}
	list, err := s.Connections.List(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &connectionListOutput{Body: ConnectionList{Connections: make([]Connection, len(list))}}
	for i, v := range list {
		if out.Body.Connections[i], err = s.connectionOf(ctx, v); err != nil {
			return nil, problemOf(err)
		}
	}
	return out, nil
}

func (s *server) connectionOutput(ctx context.Context, v connectors.View) (*connectionOutput, error) {
	c, err := s.connectionOf(ctx, v)
	if err != nil {
		return nil, problemOf(err)
	}
	return &connectionOutput{Body: c}, nil
}

func (s *server) connectionOf(ctx context.Context, v connectors.View) (Connection, error) {
	out := Connection{
		ID: v.ID, Connector: v.Connector, Name: v.Name, Config: map[string]any{}, IntervalHours: v.IntervalHours, Ready: v.Ready,
		TestedAt: v.TestedAt, HasSecret: v.HasSecret, SecretSet: v.SecretSet, SecretStore: v.SecretStore, SecretEnv: v.SecretEnv,
		Target: v.Target, ConnectorName: v.ConnectorName, FetchedTo: v.FetchedTo, NextFetchAt: v.NextFetchAt, Available: v.Available, Reason: v.Reason, CreatedAt: v.CreatedAt,
		WatchedMonths: v.WatchedMonths,
	}
	if err := json.Unmarshal(v.Config, &out.Config); err != nil {
		return Connection{}, err
	}
	if v.Test != nil {
		out.TestResult = checksOf(*v.Test)
	}
	if v.LastFetch != nil {
		f, err := s.fetchRunOf(ctx, *v.LastFetch)
		if err != nil {
			return Connection{}, err
		}
		out.LastFetch = &f
	}
	return out, nil
}

func checksOf(t connectors.TestResult) []TestCheck {
	out := make([]TestCheck, len(t.Lines))
	for i, l := range t.Lines {
		out[i] = TestCheck{State: l.State, Text: l.Text, Fix: l.Fix, Field: l.Field, Value: l.Value}
	}
	return out
}

func (s *server) fetchRunOf(ctx context.Context, f storage.FetchRun) (FetchRun, error) {
	out := FetchRun{
		ID: f.ID, JobID: f.JobID, Trigger: connectors.Trigger(f.Trigger), Status: f.Status, StartedAt: f.StartedAt, FinishedAt: f.FinishedAt,
		PeriodFrom: f.PeriodFrom, PeriodTo: f.PeriodTo, Imports: []FetchImport{}, Rows: map[string]int64{}, Notes: nonNil(f.Notes),
	}
	for kind, n := range f.Rows {
		out.Rows[string(kind)] = n
	}
	if f.Error != nil {
		out.Error = &JobError{Title: f.Error.Title, Detail: f.Error.Detail, Fix: f.Error.Fix}
	}
	for _, id := range f.ImportIDs {
		imp, err := s.Store.GetImport(ctx, id)
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		if err != nil {
			return FetchRun{}, err
		}
		fi := FetchImport{
			ID: imp.ID, Kind: imp.Kind, SourceName: imp.SourceName, State: imp.State, RowsNew: imp.RowsNew,
			RowsDuplicate: imp.RowsDuplicate, RowsConflict: imp.RowsConflict, RowsRejected: imp.RowsRejected, Problems: []string{},
		}
		if imp.Validation != nil {
			fi.Problems = fetchProblems(imp.Validation.Problems)
		}
		if s.billingConnector(imp.Origin) {
			fi.Month = importMonth(imp.Partitions)
		}
		out.Imports = append(out.Imports, fi)
	}
	return out, nil
}

// billingConnector reports whether an import comes from a billing or a quick-start connection. Each of its imports has one month.
func (s *server) billingConnector(origin *storage.ImportOrigin) bool {
	if origin == nil {
		return false
	}
	for _, c := range s.Connections.Connectors() {
		if c.ID == origin.Connector {
			return c.Description.Group == connectors.GroupBilling || c.Description.Group == connectors.GroupQuickStart
		}
	}
	return false
}

// importMonth is the month of the billing period of the partitions, for example "2026-09". It is empty when the
// partitions have no period or more than one.
func importMonth(partitions []storage.Partition) string {
	month := ""
	for _, p := range partitions {
		m := p.BillingPeriodStart.Time().Format("2006-01")
		if p.BillingPeriodStart.IsZero() || month != "" && m != month {
			return ""
		}
		month = m
	}
	return month
}

// fetchProblems are the problem lines that a fetch shows: errors and warnings. A connector leaves some optional
// columns empty by design, and the information lines repeat at each fetch, so the user cannot act on them. The
// import shows all lines (section 5.9.3, step 3).
func fetchProblems(problems []storage.Problem) []string {
	out := []string{}
	for _, p := range problems {
		if p.Level == domain.LevelInfo || p.Code == domain.ProblemOptionalFieldEmpty {
			continue
		}
		out = append(out, p.Message)
	}
	return out
}

func (s *server) createConnection(ctx context.Context, in *connectionCreateInput) (*connectionOutput, error) {
	b := in.Body
	v, err := s.Connections.Create(ctx, connectors.Input{Connector: b.Connector, Name: b.Name, IntervalHours: b.IntervalHours, Config: b.Config})
	if err != nil {
		return nil, connectionProblem(err)
	}
	return s.connectionOutput(ctx, v)
}

func (s *server) getConnection(ctx context.Context, in *connectionPath) (*connectionOutput, error) {
	if err := s.refreshPrograms(ctx); err != nil {
		return nil, problemOf(err)
	}
	v, err := s.Connections.Get(ctx, in.ID)
	if err != nil {
		return nil, problemOf(err)
	}
	return s.connectionOutput(ctx, v)
}

func (s *server) changeConnection(ctx context.Context, in *connectionChangeInput) (*connectionOutput, error) {
	b := in.Body
	v, removed, err := s.Connections.Change(ctx, in.ID, connectors.Input{Name: b.Name, IntervalHours: b.IntervalHours, Config: b.Config})
	if err != nil {
		return nil, connectionProblem(err)
	}
	out, err := s.connectionOutput(ctx, v)
	if err != nil {
		return nil, err
	}
	out.Body.SecretRemoved = removed
	return out, nil
}

func (s *server) deleteConnection(ctx context.Context, in *connectionDeleteInput) (*struct{}, error) {
	var err error
	if in.Permanent {
		err = s.Connections.Purge(ctx, in.ID)
	} else {
		err = s.Connections.Remove(ctx, in.ID)
	}
	if err != nil {
		return nil, problemOf(err)
	}
	return nil, nil
}

func (s *server) restoreConnection(ctx context.Context, in *connectionPath) (*connectionOutput, error) {
	v, err := s.Connections.Restore(ctx, in.ID)
	if err != nil {
		return nil, problemOf(err)
	}
	return s.connectionOutput(ctx, v)
}

func (s *server) setConnectionSecret(ctx context.Context, in *connectionSecretInput) (*connectionOutput, error) {
	v, err := s.Connections.SetSecret(ctx, in.ID, strings.TrimSpace(in.Body.Secret))
	if err != nil {
		return nil, connectionProblem(err)
	}
	return s.connectionOutput(ctx, v)
}

func (s *server) deleteConnectionSecret(ctx context.Context, in *connectionPath) (*connectionOutput, error) {
	v, err := s.Connections.RemoveSecret(ctx, in.ID)
	if err != nil {
		return nil, connectionProblem(err)
	}
	return s.connectionOutput(ctx, v)
}

func (s *server) testConnection(ctx context.Context, in *connectionPath) (*connectionTestOutput, error) {
	result, err := s.Connections.Test(ctx, in.ID)
	if err != nil {
		return nil, problemOf(err)
	}
	return &connectionTestOutput{Body: ConnectionTest{Ready: result.Ready(), Checks: checksOf(result)}}, nil
}

func (s *server) fetchConnection(ctx context.Context, in *connectionFetchInput) (*jobAcceptedOutput, error) {
	j, err := s.Connections.Fetch(ctx, in.ID, connectors.Trigger(in.Trigger))
	if err != nil {
		return nil, problemOf(err)
	}
	return accepted202(j), nil
}

func (s *server) listConnectionFetches(ctx context.Context, in *fetchListInput) (*fetchListOutput, error) {
	if _, err := s.Connections.Get(ctx, in.ID); err != nil {
		return nil, problemOf(err)
	}
	list, err := s.Store.ListFetchRuns(ctx, in.ID, in.Limit)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &fetchListOutput{Body: FetchList{Fetches: make([]FetchRun, len(list))}}
	for i, f := range list {
		if out.Body.Fetches[i], err = s.fetchRunOf(ctx, f); err != nil {
			return nil, problemOf(err)
		}
	}
	return out, nil
}
